package ide_test

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	globCall  = "fn f() {\n    crate::mid::encode();\n}\n"
	midFile   = "src/mid.rt"
	leftFile  = "src/mid/left.rt"
	rightFile = "src/mid/right.rt"
)

// behind is the files the call names, each relative to the project.
func behind(t *testing.T, files map[string]string) []string {
	t.Helper()

	dir := t.TempDir()
	putAll(t, dir, files)

	snapshot, err := ide.Open(dir).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	user := files[crateRoot]
	found := snapshot.At(filepath.Join(dir, "src", "lib.rt"), strings.LastIndex(user, "encode"))
	out := make([]string, 0, len(found))

	for index := range found {
		name, err := filepath.Rel(dir, found[index].File)
		if err != nil {
			t.Fatal(err)
		}

		out = append(out, filepath.ToSlash(name))
	}

	return out
}

func TestGlobReExports(t *testing.T) {
	t.Parallel()

	const (
		public  = "pub fn encode() {}\n"
		private = "fn encode() {}\n"
		root    = "mod mid;\n" + globCall
		onward  = "mod left;\npub use left::*;\n"
		both    = "mod left;\nmod right;\npub use left::*;\npub use right::*;\n"
		named   = "mod left;\nmod right;\npub use left::*;\npub use right::encode;\n"
	)

	one := func(mid, left string) map[string]string {
		return map[string]string{crateRoot: root, midFile: mid, leftFile: left}
	}
	two := func(mid, left, right string) map[string]string {
		files := one(mid, left)
		files[rightFile] = right

		return files
	}

	for name, test := range map[string]struct {
		files map[string]string
		want  string
	}{
		"a public glob":    {one(onward, public), leftFile},
		"self in the path": {one("mod left;\npub use self::left::*;\n", public), leftFile},
		"super in the path": {
			two("mod left;\nmod right;\npub use left::*;\n", "pub use super::right::*;\n", public), rightFile,
		},
		"a private item is skipped":  {two(both, private, public), rightFile},
		"two items differ":           {two(both, public, public), ""},
		"one item by two ways":       {two(both, public, "pub use super::left::*;\n"), leftFile},
		"a private use is no export": {one("mod left;\nuse left::*;\n", public), ""},
		"a crate use stays inside":   {one("mod left;\npub(crate) use left::*;\n", public), leftFile},
		"a crate item stays inside":  {one(onward, "pub(crate) "+private), leftFile},
		"a local item wins":          {one(onward+public, public), midFile},
		"a named use wins":           {two(named, public, public), rightFile},
		"a cycle ends":               {one(onward, "pub use super::*;\n"), ""},
		"a use in an inline module is no export": {
			two("mod tests {\n    pub use crate::mid::right::encode;\n}\nmod right;\n"+onward, public, public), leftFile,
		},
		"a private named use is no export": {one("mod left;\nuse left::encode;\n", public), ""},
		"a type and a function":            {one(onward, "pub struct encode {}\n"+public), leftFile + " " + leftFile},
		"an unknown crate": {map[string]string{
			crateRoot: root, midFile: "pub use vendored::*;\n", "other/src/lib.rt": public,
		}, ""},
		"a variant of an enum": {map[string]string{
			crateRoot: "mod mid;\nfn f() {\n    crate::mid::encode;\n}\n",
			midFile:   "pub enum Way { encode }\npub use self::Way::*;\n",
		}, midFile},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := strings.Join(behind(t, test.files), " "); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestPrivateGlobServesItsOwnModule(t *testing.T) {
	t.Parallel()

	got := behind(t, map[string]string{
		crateRoot:    "mod own;\nuse own::*;\nfn f() {\n    self::encode();\n}\n",
		"src/own.rt": "pub fn encode() {}\n",
	})
	if !slices.Equal(got, []string{"src/own.rt"}) {
		t.Errorf("got %q", got)
	}
}

func TestManyGlobsAreEachReadOnce(t *testing.T) {
	t.Parallel()

	const wide = 20

	globs := func(prefix string) string {
		lines := make([]string, wide)
		for index := range lines {
			lines[index] = "pub use crate::" + prefix + strconv.Itoa(index) + "::*;\n"
		}

		return strings.Join(lines, "")
	}

	files := map[string]string{crateRoot: "use crate::mid::*;\n" + globCall, midFile: globs("a")}

	for index := range wide {
		number := strconv.Itoa(index)
		files["src/a"+number+".rt"] = globs("b")
		files["src/b"+number+".rt"] = globs("c")
		files["src/c"+number+".rt"] = "pub use crate::mid::*;\n"
	}

	if got := behind(t, files); len(got) > 0 {
		t.Errorf("got %q", got)
	}
}
