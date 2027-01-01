package ide_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

func TestLoopInvariantsDeclareTheLevelOnlyWhereTheHeaderDoesNot(t *testing.T) {
	t.Parallel()

	for header, declared := range map[string]bool{
		"mod proofs ⦃this_target : ThisTarget⦄ where":               false,
		"mod proofs {𝓊} ⦃this_target : ThisTarget⦄ where":           false,
		"mod proofs {A : Type 𝓁} where":                             false,
		"mod proofs {𝓁} ⦃this_target : ThisTarget⦄ where":           true,
		"mod proofs {𝓊 𝓁 𝓋} ⦃this_target : ThisTarget⦄ where":       true,
		"mod proofs -- {𝓁}\n  {𝓊}\n  {𝓁} where":                     true,
		"-- mod proofs {𝓁} where\nmod proofs where\nf {𝓁} : Type 𝓁": false,
	} {
		got := snippetOf(t, header+"\n\n", "loop invariants")

		binds := strings.Contains(got, "} {𝓁} : ")
		if binds == declared || !strings.Contains(got, "-given {𝓁, _}") {
			t.Errorf("%q: want declared %v, got %q", header, declared, got)
		}
	}
}

func snippetOf(t *testing.T, text, label string) string {
	t.Helper()

	dir := t.TempDir()
	putAll(t, dir, map[string]string{"proofs/Invariants.antt": text})

	snapshot, err := ide.Open(dir).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	words := snapshot.Complete(ide.Read("proofs/Invariants.antt", text), len(text))
	for index := range words {
		if words[index].Label == label {
			return words[index].Insert
		}
	}

	t.Fatalf("%q: no %q", text, label)

	return ""
}
