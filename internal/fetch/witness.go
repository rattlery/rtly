package fetch

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/config"
)

const (
	envWitnessKeys   = "RTLY_WITNESS_KEYS"
	envWitnessQuorum = "RTLY_WITNESS_QUORUM"

	cosigType   = 0x04
	cosigPQType = 0x06
	pqSep       = "|"
	maxNameLen  = 255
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
	pq   *mldsa.PublicKey
	name string
	id   []byte
	pub  ed25519.PublicKey
}

type Policy struct {
	keys   []witnessKey
	quorum int
}

func parseWitnessKey(vkey string) (witnessKey, error) {
	none := witnessKey{pq: nil, name: "", id: nil, pub: nil}
	edPart, pqPart, hasPQ := strings.Cut(vkey, pqSep)

	edKey, err := splitVKey(edPart, cosigType, ed25519.PublicKeySize)
	if err != nil {
		return none, err
	}

	name := edKey.name

	key := witnessKey{pq: nil, name: name, id: edKey.keyHash, pub: ed25519.PublicKey(edKey.pub)}
	if !hasPQ {
		return key, nil
	}

	pqKey, err := splitVKey(pqPart, cosigPQType, mldsa.MLDSA44PublicKeySize)
	if err != nil || pqKey.name != name {
		return none, fmt.Errorf("%w: ML-DSA part of %q", errWitnessKey, vkey)
	}

	key.pq, err = mldsa.NewPublicKey(mldsa.MLDSA44(), pqKey.pub)
	if err != nil {
		return none, fmt.Errorf("%w: ML-DSA key: %w", errWitnessKey, err)
	}

	return key, nil
}

type vkeyParsed struct {
	name    string
	keyHash []byte
	pub     []byte
}

func splitVKey(vkey string, typ byte, size int) (vkeyParsed, error) {
	none := vkeyParsed{name: "", keyHash: nil, pub: nil}

	parts := strings.SplitN(vkey, "+", vkeyParts)
	if len(parts) != vkeyParts || parts[0] == "" {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	keyHash, err := hex.DecodeString(parts[1])
	if err != nil || len(keyHash) != cosigIDLen {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	raw, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil || len(raw) != 1+size || raw[0] != typ {
		return none, fmt.Errorf("%w: %q", errWitnessKey, vkey)
	}

	if !bytes.Equal(keyID(parts[0], typ, raw[1:]), keyHash) {
		return none, fmt.Errorf("%w: id does not match %q", errWitnessKey, vkey)
	}

	return vkeyParsed{name: parts[0], keyHash: keyHash, pub: raw[1:]}, nil
}

func keyID(name string, typ byte, pub []byte) []byte {
	data := append([]byte(name+"\n"), typ)
	sum := sha256.Sum256(append(data, pub...))

	return sum[:cosigIDLen]
}

// CheckWitnessKey reports whether vkey is a witness key the fetch path accepts.
func CheckWitnessKey(vkey string) error {
	_, err := parseWitnessKey(vkey)

	return err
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
		cfg, err := config.Load(dir)
		if err != nil {
			return none, fmt.Errorf("%w: %w", ErrUsage, err)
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
		return &shortError{got: got, want: p.quorum}
	}

	return nil
}

type shortError struct{ got, want int }

func (*shortError) Unwrap() error { return ErrVerify }

func (e *shortError) Error() string {
	return fmt.Sprintf(
		"%v: the checkpoint has %d of the %d witness cosignatures you require; "+
			"witnesses lag the hub by a few seconds after a publish, so try again shortly",
		ErrVerify, e.got, e.want,
	)
}

func (k witnessKey) cosigned(lines, text string) bool {
	stamp, found := k.edStamp(lines, text)
	if !found {
		return false
	}

	return k.pq == nil || k.pqValid(lines, text, stamp)
}

func (k witnessKey) lines(lines string) [][]byte {
	want := "— " + k.name + " "

	var out [][]byte

	for line := range strings.SplitSeq(lines, "\n") {
		encoded, found := strings.CutPrefix(line, want)
		if !found {
			continue
		}

		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(raw) > cosigIDLen+cosigTime {
			out = append(out, raw)
		}
	}

	return out
}

func (k witnessKey) edStamp(lines, text string) (uint64, bool) {
	for _, raw := range k.lines(lines) {
		if len(raw) != cosigMaxLen || !bytes.Equal(raw[:cosigIDLen], k.id) {
			continue
		}

		stamp := binary.BigEndian.Uint64(raw[cosigIDLen : cosigIDLen+cosigTime])
		msg := "cosignature/v1\ntime " + strconv.FormatUint(stamp, 10) + "\n" + text

		if ed25519.Verify(k.pub, []byte(msg), raw[cosigIDLen+cosigTime:]) {
			return stamp, true
		}
	}

	return 0, false
}

func (k witnessKey) pqValid(lines, text string, stamp uint64) bool {
	msg, ok := pqMessage(k.name, stamp, text)
	if !ok {
		return false
	}

	pqID := keyID(k.name, cosigPQType, k.pq.Bytes())

	for _, raw := range k.lines(lines) {
		if !bytes.Equal(raw[:cosigIDLen], pqID) ||
			binary.BigEndian.Uint64(raw[cosigIDLen:cosigIDLen+cosigTime]) != stamp {
			continue
		}

		if mldsa.Verify(k.pq, msg, raw[cosigIDLen+cosigTime:], &mldsa.Options{Context: ""}) == nil {
			return true
		}
	}

	return false
}

func pqMessage(name string, stamp uint64, text string) ([]byte, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) < vkeyParts || lines[0] == "" || len(lines[0]) > maxNameLen ||
		len(name) > maxNameLen {
		return nil, false
	}

	size, err := strconv.ParseUint(lines[1], 10, 64)
	if err != nil {
		return nil, false
	}

	root, err := base64.StdEncoding.DecodeString(lines[2])
	if err != nil || len(root) != sha256.Size {
		return nil, false
	}

	out := []byte("subtree/v1\n\x00")
	out = append(out, byte(len(name))) //nolint:gosec // length is at most 255
	out = append(out, name...)
	out = binary.BigEndian.AppendUint64(out, stamp)
	out = append(out, byte(len(lines[0]))) //nolint:gosec // length is at most 255
	out = append(out, lines[0]...)
	out = binary.BigEndian.AppendUint64(out, 0)
	out = binary.BigEndian.AppendUint64(out, size)

	return append(out, root...), true
}
