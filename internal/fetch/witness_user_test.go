package fetch_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/fetch"
)

type quorumCase struct {
	userNumber, projectNumber             int
	userKey, projectKey                   bool
	builtinSigns, userSigns, projectSigns bool
}

type verdict int

const (
	accepted verdict = iota
	ownUnmet
	otherUnmet
	badProject
)

func count(of ...bool) int {
	total := 0

	for _, one := range of {
		if one {
			total++
		}
	}

	return total
}

func (c quorumCase) signedOwn() bool { return c.userKey && c.userSigns }

func (c quorumCase) ownMet() bool {
	switch {
	case c.userNumber == 0:
		return !c.userKey || c.userSigns
	case c.userKey:
		return count(c.signedOwn()) >= c.userNumber
	default:
		return count(c.builtinSigns) >= c.userNumber
	}
}

func (c quorumCase) projectMet() bool {
	if c.projectNumber == 0 {
		return !c.projectKey || c.projectSigns
	}

	asked := c.projectNumber

	return count(c.signedOwn(), c.projectKey && c.projectSigns) >= asked
}

func (c quorumCase) want() verdict {
	switch {
	case c.projectNumber > count(c.userKey, c.projectKey):
		return badProject
	case !c.ownMet():
		return ownUnmet
	case !c.projectMet() || !c.builtinSigns:
		return otherUnmet
	default:
		return accepted
	}
}

func quorumCases() []quorumCase {
	out := make([]quorumCase, 0, 12<<5)

	for bits := range 1 << 5 {
		for userNumber := range 4 {
			for projectNumber := range 3 {
				out = append(out, quorumCase{
					userKey: bits&1 != 0, projectKey: bits&2 != 0,
					builtinSigns: bits&4 != 0, userSigns: bits&8 != 0, projectSigns: bits&16 != 0,
					userNumber: userNumber, projectNumber: projectNumber,
				})
			}
		}
	}

	return out
}

func writeProject(t *testing.T, dir string, keys []string, number int) {
	t.Helper()

	text := ""
	if len(keys) > 0 {
		text = "witness_keys = [\"" + strings.Join(keys, "\", \"") + "\"]\n"
	}

	if number > 0 {
		text += fmt.Sprintf("witness_quorum = %d\n", number)
	}

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func number(of int) string {
	if of > 0 {
		return strconv.Itoa(of)
	}

	return ""
}

func addUnder(t *testing.T, builtin, signers []testWitness, dir string) error {
	t.Helper()

	site := newRootSite(t)
	site.body = site.sign(t, 1, builtin...)
	site.hub.Mutate = cosign(signers...)

	return add(t, site.client(t), dir)
}

func TestTheUsersNumberWinsOverTheProject(t *testing.T) {
	builtin := newWitness(t, "w.test/builtin")
	mine := newWitness(t, "w.test/mine")
	theirs := newWitness(t, "w.test/theirs")

	for _, one := range quorumCases() {
		t.Run(fmt.Sprintf("%+v", one), func(t *testing.T) {
			own := ""
			if one.userKey {
				own = mine.vkey()
			}

			t.Setenv("RTLY_WITNESS_KEYS", own)
			t.Setenv("RTLY_WITNESS_QUORUM", number(one.userNumber))

			var listed []string
			if one.projectKey {
				listed = []string{theirs.vkey()}
			}

			dir := t.TempDir()
			writeProject(t, dir, listed, one.projectNumber)

			var signers []testWitness

			for index, signs := range []bool{one.builtinSigns, one.userSigns, one.projectSigns} {
				if signs {
					signers = append(signers, []testWitness{builtin, mine, theirs}[index])
				}
			}

			judge(t, one.want(), one.userNumber, addUnder(t, []testWitness{builtin}, signers, dir))
		})
	}
}

func judge(t *testing.T, want verdict, number int, err error) {
	t.Helper()

	switch {
	case want == accepted:
		if err != nil {
			t.Fatalf("want it accepted, got %v", err)
		}
	case want == badProject:
		if !errors.Is(err, witness.ErrQuorum) {
			t.Fatalf("want a wrong rtly.toml, got %v", err)
		}
	case fetch.ExitCode(err) != fetch.ExitVerify:
		t.Fatalf("want a verify refusal, got %v", err)
	default:
		blames(t, want, number, err.Error())
	}
}

func blames(t *testing.T, got verdict, number int, said string) {
	t.Helper()

	blamed := got == ownUnmet && number > 0

	want := fmt.Sprintf("your own RTLY_WITNESS_QUORUM is %d", number)

	if strings.Contains(said, "RTLY_WITNESS_QUORUM is ") != blamed ||
		blamed && !strings.Contains(said, want) {
		t.Fatalf("who is blamed is wrong: %s", said)
	}
}

func TestOneWitnessCountsOnceTowardTheUsersNumber(t *testing.T) {
	signer := newWitness(t, "w.test/builtin")
	t.Setenv("RTLY_WITNESS_KEYS", signer.vkey()+" "+signer.vkey())
	t.Setenv("RTLY_WITNESS_QUORUM", "2")

	err := addUnder(t, []testWitness{signer}, []testWitness{signer}, t.TempDir())
	judge(t, ownUnmet, 2, err)
}

func TestAProjectThatListsOneWitnessTwiceStaysAccepted(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")
	t.Setenv("RTLY_WITNESS_QUORUM", "")

	first := newWitness(t, "w.test/one")
	second := testWitness{name: "w.test/again", priv: first.priv, pub: first.pub}
	quantum := newPQWitness(t)

	for name, one := range map[string]struct {
		cosign func(string, []byte) []byte
		keys   []string
	}{
		"two names":              {cosign(first, second), []string{first.vkey(), second.vkey()}},
		"plain and post-quantum": {cosignPQ(t, quantum), []string{quantum.ed.vkey(), quantum.vkey()}},
	} {
		dir := t.TempDir()
		writeProject(t, dir, one.keys, 2)

		err := addWith(t, dir, one.cosign)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestTheProjectsRefusalNamesRtlyToml(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")
	t.Setenv("RTLY_WITNESS_QUORUM", "")

	wit := newWitness(t, "w.test/one")

	for asked, want := range map[int]string{
		0: "rtly.toml asks for a witness quorum of 1 and lists 1 in witness_keys",
		2: "rtly.toml asks for a witness quorum of 2 and lists 1 in witness_keys",
	} {
		dir := t.TempDir()
		writeProject(t, dir, []string{wit.vkey()}, asked)

		err := addWith(t, dir, nil)
		if err == nil || fetch.ExitCode(err) != fetch.ExitVerify ||
			!strings.Contains(err.Error(), want) {
			t.Fatalf("quorum %d: got %v", asked, err)
		}
	}
}

func TestANegativeNumberIsRefused(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")
	t.Setenv("RTLY_WITNESS_QUORUM", "-1")

	err := add(t, newHub(t).Client(), t.TempDir())
	if !errors.Is(err, witness.ErrQuorum) {
		t.Fatalf("got %v", err)
	}
}
