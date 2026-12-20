package fetch

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	envWitnessKeys   = "RTLY_WITNESS_KEYS"
	envWitnessQuorum = "RTLY_WITNESS_QUORUM"
	configName       = "rtly.toml"

	cosigType   = 0x04
	cosigIDLen  = 4
	cosigTime   = 8
	cosigMaxLen = cosigIDLen + cosigTime + ed25519.SignatureSize
	vkeyParts   = 3
)

var (
	errWitnessKey = errors.New("witness key is not valid")
	errQuorum     = errors.New("witness quorum is not valid")
)

type witnessKey struct {
	name string
	id   []byte
	pub  ed25519.PublicKey
}

type Policy struct {
	keys   []witnessKey
	quorum int
}

type config struct {
	WitnessKeys   []string `toml:"witness_keys"`
	WitnessQuorum int      `toml:"witness_quorum"`
}

func parseWitnessKey(vkey string) (witnessKey, error) {
	none := witnessKey{name: "", id: nil, pub: nil}

	nameAndRest := strings.SplitN(vkey, "+", vkeyParts)
	if len(nameAndRest) != vkeyParts {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	name := nameAndRest[0]

	keyHash, err := hex.DecodeString(nameAndRest[1])
	if err != nil || len(keyHash) != cosigIDLen {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	raw, err := base64.StdEncoding.DecodeString(nameAndRest[2])
	if err != nil || len(raw) != 1+ed25519.PublicKeySize || raw[0] != cosigType {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	pub := ed25519.PublicKey(raw[1:])
	if !bytes.Equal(keyID(name, pub), keyHash) {
		return none, fmt.Errorf("%w: id does not match %q", errWitnessKey, vkey)
	}

	return witnessKey{name: name, id: keyHash, pub: pub}, nil
}

func keyID(name string, pub ed25519.PublicKey) []byte {
	data := append([]byte(name+"\n"), cosigType)
	sum := sha256.Sum256(append(data, pub...))

	return sum[:cosigIDLen]
}

func NewPolicy(vkeys []string, quorum int) (Policy, error) {
	none := Policy{keys: nil, quorum: 0}
	seen := map[string]bool{}

	var keys []witnessKey

	for _, vkey := range vkeys {
		vkey = strings.TrimSpace(vkey)
		if vkey == "" || seen[vkey] {
			continue
		}

		seen[vkey] = true

		key, err := parseWitnessKey(vkey)
		if err != nil {
			return none, err
		}

		keys = append(keys, key)
	}

	if quorum == 0 {
		quorum = len(keys)
	}

	if quorum < 1 && len(keys) > 0 || quorum > len(keys) {
		return none, fmt.Errorf("%w: %d of %d witnesses", errQuorum, quorum, len(keys))
	}

	return Policy{keys: keys, quorum: quorum}, nil
}

func (p Policy) Active() bool { return len(p.keys) > 0 }

func LoadPolicy(dir string) (Policy, error) {
	none := Policy{keys: nil, quorum: 0}
	vkeys := strings.FieldsFunc(os.Getenv(envWitnessKeys), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == ';'
	})

	quorum := 0

	if text := os.Getenv(envWitnessQuorum); text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return none, fmt.Errorf("%w: %s", errQuorum, envWitnessQuorum)
		}

		quorum = parsed
	}

	if dir != "" {
		var cfg config

		_, err := toml.DecodeFile(filepath.Join(dir, configName), &cfg)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return none, fmt.Errorf("%s: %w", configName, err)
		}

		vkeys = append(vkeys, cfg.WitnessKeys...)

		if cfg.WitnessQuorum != 0 {
			quorum = cfg.WitnessQuorum
		}
	}

	return NewPolicy(vkeys, quorum)
}

func (p Policy) check(body []byte, text string) error {
	if !p.Active() {
		return nil
	}

	_, sigs, found := bytes.Cut(body, []byte("\n\n"))
	if !found {
		return fmt.Errorf("%w: checkpoint is malformed", ErrVerify)
	}

	lines := string(sigs)
	got := 0

	for _, key := range p.keys {
		if key.cosigned(lines, text) {
			got++
		}
	}

	if got < p.quorum {
		return fmt.Errorf(
			"%w: the checkpoint has %d of the %d witness cosignatures you require; "+
				"witnesses lag the hub by a few seconds after a publish, so try again shortly",
			ErrVerify, got, p.quorum,
		)
	}

	return nil
}

func (k witnessKey) cosigned(lines, text string) bool {
	want := "— " + k.name + " "

	for line := range strings.SplitSeq(lines, "\n") {
		encoded, found := strings.CutPrefix(line, want)
		if !found {
			continue
		}

		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(raw) != cosigMaxLen || !bytes.Equal(raw[:cosigIDLen], k.id) {
			continue
		}

		stamp := binary.BigEndian.Uint64(raw[cosigIDLen : cosigIDLen+cosigTime])
		msg := "cosignature/v1\ntime " + strconv.FormatUint(stamp, 10) + "\n" + text

		if ed25519.Verify(k.pub, []byte(msg), raw[cosigIDLen+cosigTime:]) {
			return true
		}
	}

	return false
}
