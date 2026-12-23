package calls_test

import (
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/diff"
)

const (
	mainFile  = "src/main.rt"
	buildFile = "BUILD.bazel"
	release   = "1.0.0"
	libBuild  = "rattle_library(\n    name = \"lib\",\n    crate_name = \"acme_lib\",\n)\n"
	libCode   = `#![targets("x86_64-linux")]
pub mod text;
mod inner;
pub use inner::hidden as shown;
pub use text::*;

pub fn sure(n: u32) -> u32
    ensures small { result ≤ n }
{ n }

#[total]
pub fn marked() {}

pub fn bare() {}

pub struct Table;

impl Table {
    pub fn new() -> Table always { ⊤ } { Table }
    pub fn len(&self) -> usize { 0 }
}

impl Default for Table {
    fn default() -> Table { Table }
}

pub trait Shape {
    fn area(&self) -> u32;
    fn unit() -> u32;
}
`
)

func tree(files map[string]string) fs.FS {
	out := fstest.MapFS{}
	for name, text := range files {
		out[name] = &fstest.MapFile{Data: []byte(text), Mode: 0, ModTime: time.Time{}, Sys: nil}
	}

	return out
}

func library() calls.Package {
	return calls.Package{Name: "acme/lib", Version: release, Files: tree(map[string]string{
		buildFile:      libBuild,
		"src/lib.rt":   libCode,
		"src/text.rt":  "pub fn trim() {}\n",
		"src/inner.rt": "pub fn hidden() {}\n",
	})}
}

func scan(t *testing.T, project map[string]string, pkgs ...calls.Package) calls.Found {
	t.Helper()

	found, err := calls.Scan(tree(project), pkgs)
	if err != nil {
		t.Fatal(err)
	}

	return found
}

func listed(found *calls.Found) string {
	var out []string

	for _, used := range found.Used {
		for _, item := range used.Functions {
			out = append(out, item.Name+" "+strconv.Itoa(item.Calls)+" "+item.First)
		}
	}

	slices.Sort(out)

	return strings.Join(out, "\n")
}

func TestPathCallsAreResolved(t *testing.T) {
	t.Parallel()

	for name, item := range map[string]struct {
		code string
		want string
		lost int
	}{
		"full path": {"fn main() { acme_lib::sure(1); ::acme_lib::sure(2); }", "acme_lib::sure 2 src/main.rt:1", 0},
		"alias":     {"use acme_lib::sure as safe;\nfn main() { safe(1); }", "acme_lib::sure 1 src/main.rt:2", 0},
		"crate alias": {
			"use acme_lib as lib;\nfn main() { lib::text::trim(); }", "acme_lib::text::trim 1 src/main.rt:2", 0,
		},
		"re-export": {
			"use acme_lib::{shown, trim};\nfn main() { shown(); trim(); }",
			"acme_lib::inner::hidden 1 src/main.rt:2\nacme_lib::text::trim 1 src/main.rt:2", 0,
		},
		"glob":     {"use acme_lib::*;\nfn main() { bare(); }", "acme_lib::bare 1 src/main.rt:2", 0},
		"type":     {"use acme_lib::Table as T;\nfn main() { T::new(); }", "acme_lib::Table::new 1 src/main.rt:2", 0},
		"in block": {"fn main() { use acme_lib::bare; bare(); }", "acme_lib::bare 1 src/main.rt:1", 0},
		"own name": {"use acme_lib::*;\nfn bare() {}\nfn main() { bare(); }", "", 0},
		"closure":  {"use acme_lib::bare;\nfn f(bare: fn()) { bare(); }", "", 1},
		"shadowed later": {
			"use acme_lib::sure;\nfn main() { let sure = sure(1); }", "acme_lib::sure 1 src/main.rt:2", 0,
		},
		"proofs": {
			"use acme_lib::sure;\nfn f() ensures { sure(1) ≡ 1 } { ghost { sure(1) }; }", "", 0,
		},
		"text": {"fn main() { \"acme_lib::bare()\"; /* acme_lib::bare() */ } // acme_lib::bare()", "", 0},
		"test": {"#[cfg(test)]\nmod tests { fn f() { acme_lib::bare(); } }" +
			"\n#[test]\nfn g() { acme_lib::bare(); }", "", 0},
		"missing":     {"fn main() { acme_lib::gone(); }", "", 1},
		"not locked":  {"use other::run;\nfn main() { run(); }", "", 1},
		"standard":    {"use std::mem::swap;\nfn main() { swap(); Vec::new(); Some(1); }", "", 0},
		"parameter":   {"fn f<T: Own>() { T::own(); T::other(); }", "", 0},
		"trait maybe": {"use acme_lib::Shape;\nfn f<T: Shape>() { T::unit(); }", "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := scan(t, map[string]string{mainFile: item.code}, library())
			if got := listed(&found); got != item.want || found.Lost != item.lost {
				t.Fatalf(
					"got %q and %d unresolved, want %q and %d",
					got,
					found.Lost,
					item.want,
					item.lost,
				)
			}
		})
	}
}

func TestMethodCallsAreCountedNotGuessed(t *testing.T) {
	t.Parallel()

	found := scan(t, map[string]string{
		mainFile: "fn main() { let t = acme_lib::Table::new(); t.len(); t.other::<u8>(); t.field; }",
	}, library())
	if found.Methods != 2 || found.Similar != 1 || found.Lost != 0 {
		t.Fatalf("%+v", found)
	}
}

func TestTestCratesAreKnownButNotScanned(t *testing.T) {
	t.Parallel()

	found := scan(t, map[string]string{
		buildFile: "rattle_binary(\n    name = \"app\",\n)\n\nproto_code(\n    name = \"made\",\n)\n",
		mainFile:  "use helper::start;\nuse made::Message;\nfn main() { start(); Message::new(); }",

		"tests/BUILD":      "rattle_library(\n    name = \"helper\",\n)\n",
		"tests/src/lib.rt": "pub fn start() { acme_lib::bare(); }",
	}, library())
	if got := listed(&found); got != "" || found.Lost != 0 {
		t.Fatal(got, found.Lost, found.Open)
	}
}

func TestNamesInCirclesEnd(t *testing.T) {
	t.Parallel()

	names := strings.Fields("a b c d e f g h i j k l m")
	globs := " pub use crate::" + strings.Join(names, "::*; pub use crate::") + "::*; }\n"
	code := "type A = B::X;\ntype B = A::X;\nuse crate::a::*;\nmod " +
		strings.Join(names, " {"+globs+"mod ") + " {" + globs

	found := scan(t, map[string]string{
		mainFile: code + "fn main() { A::new(); nowhere(); acme_lib::bare(); }",
	}, library())
	if got := listed(&found); got != "acme_lib::bare 1 src/main.rt:17" {
		t.Fatal(got)
	}
}

func claim(covers, status string) claims.Property {
	return claims.Property{
		Name: covers, Status: status, Covers: covers, Says: "", Scope: "", Statement: "",
	}
}

func TestJudgeTellsProvedFromTheRest(t *testing.T) {
	t.Parallel()

	found := scan(t, map[string]string{
		mainFile: "use acme_lib::*;\nfn main() { sure(1); sure(2); marked(); bare(); Table::new(); }",
	}, library())

	used := &found.Used[0]
	for _, item := range used.Functions {
		if item.Contract != calls.Unread {
			t.Fatalf("%+v", item)
		}
	}

	used.Judge([]claims.Property{
		claim("acme_lib::sure", diff.StatusProved), claim("acme_lib::new", "assumed"),
		claim("acme-lib::new", diff.StatusProved),
	})

	want := []string{
		"acme_lib::bare " + calls.Missing, "acme_lib::Table::new " + calls.Written,
		"acme_lib::marked " + calls.Written, "acme_lib::sure " + calls.Proved,
	}

	got := make([]string, 0, len(used.Functions))
	for _, item := range used.Functions {
		got = append(got, item.Name+" "+item.Contract)
	}

	proved, others := used.Count()
	if !slices.Equal(got, want) || proved != 2 || others != 3 {
		t.Fatal(got, proved, others)
	}
}
