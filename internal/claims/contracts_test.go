package claims_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const contractSample = `#![dialect(Rust)]

// ensures { fake } in a comment
#[total]
pub fn max(x: u8, y: u8) -> u8
    requires { x < 200 }
    ensures { result ≡ specs.larger x y }
{
    if x < y { y } else { x } // "}" in a comment
}

pub fn push(&mut self, value: T)
    ensures grew { length self.new ≡ length self.old + 1 }
    ensures last { last self.new ≡ value }
    ghost limit: { ℕ }
{
    let s = "{ ensures { nope } }";
}

pub fn plain(x: u8) -> u8 { x }
`

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func TestSourceProperties(t *testing.T) {
	t.Parallel()

	dir := writeTree(t, map[string]string{
		"src/lib.rt":        contractSample,
		"src/text/mod.rt":   "pub fn f() -> u8 ensures { result ≡ 1 } { 1 }",
		"lemmas/Round.antt": "pub round-trip {𝓁} : ∀ x. decode (encode x) ≡ x\n  → ⊤\n\npub other : ⊤\n",
		"proofs/Ignored.rt": "fn g() ensures { ⊥ } {}",
	})

	got := claims.SourceProperties(dir, "demo", []string{"Prim.Axiom.lem"}, nil)

	want := map[string][3]string{
		"max total": {"demo::max", "#[total]", "assumes Prim.Axiom.lem"},
		"max": {
			"demo::max",
			"requires { x < 200 }\nensures { result ≡ specs.larger x y }",
			"",
		},
		"push.grew":  {"demo::push", "ensures { length self.new ≡ length self.old + 1 }", ""},
		"push.last":  {"demo::push", "ensures { last self.new ≡ value }", ""},
		"f":          {"demo::text::f", "ensures { result ≡ 1 }", ""},
		"round-trip": {"demo::lemmas::Round::round-trip", "∀ x. decode (encode x) ≡ x → ⊤", ""},
		"other":      {"demo::lemmas::Round::other", "⊤", ""},
	}

	if len(got) != len(want) {
		t.Fatalf("got %d properties: %+v", len(got), got)
	}

	for _, prop := range got {
		exp, ok := want[prop.Name]
		if !ok {
			t.Errorf("unexpected property %q", prop.Name)

			continue
		}

		if prop.Covers != exp[0] || prop.Statement != exp[1] || prop.Status != "proved" {
			t.Errorf("%q = %+v", prop.Name, prop)
		}

		if prop.Name == "max total" && prop.Scope != exp[2] {
			t.Errorf("scope = %q", prop.Scope)
		}
	}
}

func TestSourcePropertiesUnprovedModule(t *testing.T) {
	t.Parallel()

	dir := writeTree(
		t,
		map[string]string{"src/io.rt": "pub fn f() -> u8 ensures { result ≡ 1 } { 1 }"},
	)

	got := claims.SourceProperties(dir, "demo", nil, []string{"io"})
	if len(got) != 1 || got[0].Status != "assumed" {
		t.Errorf("got %+v", got)
	}
}
