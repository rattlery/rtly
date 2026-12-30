package promise_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/promise"
)

const (
	low  = "ensures low { result <= x }"
	high = "ensures high { result >= 0 }"
)

func abs(clauses string) string {
	return "pub fn abs(x: i64) -> i64\n" + clauses + "\n{ x }\n"
}

func tree(files ...string) fstest.MapFS {
	out := fstest.MapFS{}

	for index, text := range files {
		if index%2 == 1 {
			out[files[index-1]] = &fstest.MapFile{ //nolint:gosec // index is odd
				Data: []byte(text), Mode: 0, ModTime: time.Time{}, Sys: nil,
			}
		}
	}

	return out
}

func TestOwn(t *testing.T) {
	t.Parallel()

	before := tree("src/lib.rt", "mod a;\n", "src/a.rt", abs(low+"\n"+high))
	moved := tree("src/lib.rt", "mod b;\n", "src/b.rt", abs(low+"\n"+high))

	for name, one := range map[string]struct {
		now  fstest.MapFS
		want []string
	}{
		"dropped": {
			tree("src/lib.rt", "mod a;\n", "src/a.rt", abs(high)),
			[]string{"abs.low: stated before, now missing"},
		},
		"reworded": {
			tree("src/lib.rt", "mod a;\n", "src/a.rt", abs(low+"\nensures high { result > -1 }")),
			[]string{"abs.high: statement changed, check it is not weaker"},
		},
		"moved": {moved, nil},
	} {
		changes, err := promise.Own(before, one.now, "m")
		if err != nil || len(changes) != len(one.want) {
			t.Fatal(name, changes, err)
		}

		for index, want := range one.want {
			if !strings.HasPrefix(changes[index].Text, want) || !changes[index].Weaker {
				t.Error(name, changes[index].Text)
			}
		}
	}

	_, err := promise.Own(before, tree("src/lib.rt", "mod a;\n", "src/a.rt", "pub fn abs( {"), "m")
	if !errors.Is(err, promise.ErrUnread) {
		t.Error("broken source:", err)
	}
}

func TestOwnTooMany(t *testing.T) {
	t.Parallel()

	source := make([]string, claims.MaxProperties+1)
	for index := range source {
		source[index] = "fn f" + strconv.Itoa(index) + "() ensures { true } {}\n"
	}

	many := tree("src/lib.rt", strings.Join(source, ""))

	_, err := promise.Own(many, many, "m")
	if !errors.Is(err, promise.ErrTooMany) {
		t.Error(err)
	}
}

func installed(t *testing.T, name, from string) string {
	t.Helper()

	dir := t.TempDir()

	for path, text := range map[string]string{
		".rtly/pkgs/" + name + "/1.0.0/src/lib.rt": from,
		"src/lib.rt": "use rtly_acme_lib::abs;\npub fn main() { abs(1); }\n",
	} {
		full := filepath.Join(dir, filepath.FromSlash(path))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err == nil {
			err = os.WriteFile(full, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	err := lock.Write(dir, lock.File{Packages: []lock.Package{{
		Name: name, Version: "1.0.0", SHA256: strings.Repeat("0", 64), Publisher: "acme",
		Index: 0, Direct: true, Signed: "", Module: "",
	}}})
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestUpdate(t *testing.T) {
	t.Parallel()

	const name = "github.com/acme/lib"

	from := abs(low + "\n" + high)
	next := abs("requires { x > 0 }\n" + high)
	dir := installed(t, name, from)

	now, err := ide.Open(dir).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	got, err := promise.Update(now, name, tree("src/lib.rt", from), tree("src/lib.rt", next))
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}

	if got[0].Function != "lib::abs" ||
		strings.Join(got[0].Lost, ",") != "abs.low,abs.high: changed, check it is not weaker" ||
		strings.Join(got[0].New, ",") != "x > 0" {
		t.Errorf("%+v", got[0])
	}
}
