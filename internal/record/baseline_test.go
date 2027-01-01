package record_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/record"
)

const (
	libFile   = "src/lib.rt"
	proofFile = "proofs/Lib.antt"
)

const reviewed = `#![dialect(Rust)]

#[never_panics]
pub fn halve(x: u32) -> u32
    requires { x < 100 }
    ensures small { result <= x }
    ensures { result < 50 }
{
    x / 2
}

pub fn last(x: u32) -> u32
    ensures { result == x }
{
    todo!()
}
`

func compared(before, now map[string]string) []record.Difference {
	was, is := record.Read(before), record.Read(now)

	return record.Compare(&was, &is)
}

func said(found []record.Difference) string {
	var out strings.Builder

	for _, one := range found {
		_, _ = out.WriteString(one.Text)
		if one.Weaker {
			_, _ = out.WriteString(" [weaker]")
		}

		_, _ = out.WriteString(" | " + one.Was + " | " + one.Now + "\n")
	}

	return out.String()
}

func TestAReformattedFileIsQuiet(t *testing.T) {
	t.Parallel()

	formatted := strings.NewReplacer(
		"requires { x < 100 }", "// below a hundred\n    requires {x<100}",
		"ensures small { result <= x }\n    ensures { result < 50 }",
		"ensures small {\n        result<=x\n    }\n    ensures { result < 50 /* why */ }",
		"x / 2", "x/2 /* half */",
		"\n", "\r\n",
	).Replace(reviewed)

	got := compared(map[string]string{libFile: reviewed}, map[string]string{libFile: formatted})
	if len(got) != 0 {
		t.Error(said(got))
	}
}

func TestAWeakerContractIsNamed(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]struct{ old, new, want string }{
		"reworded": {
			"result < 50", "result < 60",
			"src/lib.rt::halve ensures #1: statement changed, check it is not weaker [weaker]",
		},
		"removed": {"ensures small { result <= x }", "", "halve ensures small"},
		"mark":    {"#[never_panics]\n", "", "halve never_panics #1"},
	} {
		now := strings.Replace(reviewed, change.old, change.new, 1)
		got := said(compared(
			map[string]string{libFile: reviewed}, map[string]string{libFile: now},
		))

		if !strings.Contains(got, change.want) || !strings.Contains(got, "[weaker]") {
			t.Error(name, got)
		}

		if strings.Count(got, "\n") != 1 {
			t.Error(name, "one change is one line:", got)
		}
	}
}

func TestANewPreconditionHoleAndAxiomAreListed(t *testing.T) {
	t.Parallel()

	now := strings.Replace(
		reviewed,
		"requires { x < 100 }",
		"requires { x < 100 } requires { x > 3 }",
		1,
	)
	now = strings.Replace(now, "    x / 2\n", "    unimplemented!()\n", 1)
	got := said(compared(
		map[string]string{libFile: reviewed, proofFile: "mod M where\n  pub a : Nat\n"},
		map[string]string{libFile: now, proofFile: "mod M where\n  axiom trust-me : Nat\n"},
	))

	for _, want := range []string{
		"src/lib.rt::halve requires #2: added",
		"hole halve in src/lib.rt: new",
		"axiom trust-me in proofs/Lib.antt: new",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}

	if strings.Contains(got, "last") {
		t.Error("what did not change is listed:", got)
	}
}

func TestAMovedFunctionIsQuiet(t *testing.T) {
	t.Parallel()

	head, tail, _ := strings.Cut(reviewed, "pub fn last")
	body := strings.TrimPrefix(head, "#![dialect(Rust)]\n\n")

	got := compared(
		map[string]string{libFile: reviewed},
		map[string]string{libFile: "pub fn last" + tail + "\n" + body},
	)
	for _, one := range got {
		if one.Weaker {
			t.Error(said(got))
		}
	}
}
