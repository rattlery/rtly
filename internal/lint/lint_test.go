package lint_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lint"
)

const (
	head = "fn f(x: u64) -> (result: u64)\n"
	body = "\n{ x }\n"
)

func clause(text string) string { return head + text + body }

func TestEachRule(t *testing.T) {
	t.Parallel()

	for rule, cases := range map[string]struct{ warns, quiet []string }{
		lint.AlwaysTrue: {
			warns: []string{
				clause("ensures { ⊤ }"), clause("ensures { result ≡ result }"),
				clause("ensures { result >= result }"),
			},
			quiet: []string{
				clause("ensures { result ≡ x }"), clause("ensures { result > 0 }"),
				clause("ensures { x = 0 → result = 0 }"),
			},
		},
		lint.NoResult: {
			warns: []string{
				clause("ensures { x < 10 }"), clause("ensures { x = x + 0 }"),
				clause("ensures { x > 1 }\n    ensures { x > 2 }"),
			},
			quiet: []string{
				clause("ensures { result < 10 }"), clause("total_if { x < 3 }\n ensures { x < 3 }"),
				"fn f(x: &mut u64)\n    ensures { ^x = 1 }\n{ }\n",
			},
		},
		lint.Contradiction: {
			warns: []string{
				clause("requires { x < 3 && x >= 3 }"),
				clause("requires { x < 3 }\n    requires { x ≥ 3 }"),
				clause("requires { (s.len() >= n) ∧ (s.len() < n) }"),
			},
			quiet: []string{
				clause("requires { x < 3 && y >= 3 }"), clause("requires { x < 3 || x >= 3 }"),
				clause("requires { x <= 3 && x >= 3 }"),
			},
		},
		lint.Unsafe: {
			warns: []string{
				head + "{ unsafe { x } }", "unsafe fn f() {}",
				"fn f() {\n    let y = unsafe { g() };\n}",
			},
			quiet: []string{
				clause("requires { x < 3 }") + "// unsafe", "fn f() { g(\"unsafe\") }",
				head + "ensures { result = x }\n{ unsafe { x } }",
			},
		},
		lint.OpenProof: {
			warns: []string{
				"fn f() { todo!() }", "fn f() { unimplemented!() }", "fn f() { todo!(\"later\") }",
			},
			quiet: []string{
				"fn f() { g() } // todo!()", "fn f() { g(\"todo!()\") }", "fn todo() { todo() }",
			},
		},
	} {
		checkRule(t, rule, cases.warns, cases.quiet)
	}
}

func TestAnttAxiomsAndHoles(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"axiom a : Nat":                  lint.Axiom,
		"axiom b (n : Nat) : Nat":        lint.Axiom,
		"private axiom c : Nat":          lint.Axiom,
		"theorem t : Nat := ?h":          lint.OpenProof,
		"def d : Nat := f ?a b":          lint.OpenProof,
		"lemma l : Nat := by exact ?x":   lint.OpenProof,
		"def axiom_of : Nat := 1":        "",
		"-- axiom a : Nat ?h":            "",
		"def s : String := \"axiom ?h\"": "",
	} {
		got := strings.Join(rules("a.antt", text), " ")
		if got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
}

func TestAnttAxiomsInEveryFormTheCompilerReads(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"axiom pub c : Nat":                                        "c",
		"instance axiom c : Nat":                                   "c",
		"instance axiom pub c : Nat":                               "c",
		"instance\n  axiom c : Nat":                                "c",
		"axiom\n  c : Nat":                                         "c",
		"axiom pub\n  c : Nat":                                     "c",
		"axiom\n  pub c : Nat":                                     "c",
		"axiom {- why -} c : Nat":                                  "c",
		"{- why -}axiom c : Nat":                                   "c",
		"mod _ (A : Type) where\n  axiom c : A":                    "c",
		"mod M where\n  mod N where\n    axiom pub c : Nat":        "c",
		"mod M where axiom c : Nat\n            axiom d : Nat":     "c d",
		"axiom pub ◌+◌ {ℓ} : Type ℓ":                               "◌+◌",
		"axiom «in» : Nat":                                         "in",
		"protected axiom c : Nat":                                  "c",
		"noncomputable axiom c : Nat":                              "c",
		"@[simp] axiom c : Nat":                                    "c",
		"pub(crate) axiom c : Nat":                                 "c",
		"private protected noncomputable\n  @[simp] axiom c : Nat": "c",
		"«axiom» : Nat":                                            "",
		"f : Nat\nf = +axiom + axiom-free + Prim.Axiom.lem":        "",
		"{- axiom c : Nat -}":                                      "",
	} {
		file := ide.Read("a.antt", text)

		var names []string

		for _, found := range lint.Check(file) {
			if found.Rule == lint.Axiom {
				names = append(names, text[found.At.Start:found.At.End])
			}
		}

		if got := strings.Join(names, " "); got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
}

func checkRule(t *testing.T, rule string, warns, quiet []string) {
	t.Helper()

	for _, text := range warns {
		if got := rules("a.rt", text); !slices.Contains(got, rule) {
			t.Errorf("%s: %q gives %v", rule, text, got)
		}
	}

	for _, text := range quiet {
		if got := rules("a.rt", text); slices.Contains(got, rule) {
			t.Errorf("%s: %q warns", rule, text)
		}
	}
}

func rules(name, text string) []string {
	found := lint.Check(ide.Read(name, text))

	out := make([]string, 0, len(found))
	for _, one := range found {
		out = append(out, one.Rule)
	}

	return out
}

func TestAnAllowCommentSilencesItsLineAndTheNext(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]int{
		"fn f() { todo!() } // rattlery: allow(open_proof)":         0,
		"// rattlery: allow(axiom, open_proof)\nfn f() { todo!() }": 0,
		"// rattlery: allow(axiom)\nfn f() { todo!() }":             1,
		"// rattlery: allow(open_proof)\n\nfn f() { todo!() }":      1,
	} {
		if got := len(lint.Check(ide.Read("a.rt", text))); got != want {
			t.Errorf("%q gives %d findings, want %d", text, got, want)
		}
	}
}

func TestEveryRuleIsAKeyOfTheManifest(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	text := "[lint]\n" + strings.Join(lint.Rules(), " = \"off\"\n") + " = \"off\"\n"

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if unknown := config.Unknown(dir); len(unknown) != 0 {
		t.Error(unknown)
	}
}

// The clauses the editor shows must be those the hub reads, or a user sees another contract.
func TestClausesOfTheTwinAreThoseTheHubReads(t *testing.T) {
	t.Parallel()

	listed, err := exec.CommandContext(
		t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/rattlery/core",
	).Output()
	if err != nil {
		t.Fatal(err)
	}

	twin := filepath.Join(strings.TrimSpace(string(listed)), "twin")

	read, err := os.ReadFile(filepath.Join(twin, "src", "lib.rt")) //nolint:gosec // our own module
	if err != nil {
		t.Fatal(err)
	}

	mine := clausesOf(ide.Read("lib.rt", string(read)))

	compared := 0

	for _, property := range claims.SourceProperties(twin, "twin", nil, nil) {
		_, name, found := strings.Cut(property.Covers, "::")

		theirs := squash(property.Statement)
		if !found ||
			!strings.HasPrefix(theirs, "requires") && !strings.HasPrefix(theirs, "ensures") {
			continue
		}

		compared++

		if got := mine[name[strings.LastIndex(name, ":")+1:]]; got != theirs {
			t.Errorf("%s: read %q, the hub reads %q", name, got, theirs)
		}
	}

	if compared == 0 {
		t.Error("no property was compared")
	}
}

func squash(text string) string {
	return strings.NewReplacer("{", "", "}", "", " ", "", "\n", "", "\t", "", "\r", "").
		Replace(text)
}

func clausesOf(file *ide.File) map[string]string {
	out := map[string]string{}

	for index := range file.Items {
		for _, one := range file.Items[index].Clauses {
			if one.Kind == "requires" || one.Kind == "ensures" {
				out[file.Items[index].Name] += one.Kind + squash(one.Text)
			}
		}
	}

	return out
}
