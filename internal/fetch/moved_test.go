package fetch_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const indexPath = "/index/"

func movedHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.New(t, "new", "born", map[string][]byte{v100: fetchtest.Tar(t)})
	hub.AddMoved(t, "old/lib", map[string][]byte{v100: fetchtest.TarWith(t, "module old\n")})

	return hub
}

func install(t *testing.T, client *fetch.Client, dir, text string) (lock.Package, error) {
	t.Helper()

	got, err := client.Fetch(t.Context(), dir, text)

	return got.Package, err //nolint:wrapcheck // the test reads the error as it is
}

func TestMovedAndFullNamedTogether(t *testing.T) {
	t.Parallel()

	hub := movedHub(t)
	client, dir := hub.Client(), t.TempDir()

	for text, want := range map[string][3]string{
		"github.com/old/lib@1.0.0":  {"github.com/old/lib", "old/lib", "rtly_old_lib"},
		"github.com/new/born@1.0.0": {"github.com/new/born", "", "rtly_github.com_new_born"},
	} {
		got, err := install(t, client, dir, text)
		if err != nil {
			t.Fatal(err)
		}

		if got.Name != want[0] || got.Signed != want[1] || got.Module != want[2] {
			t.Errorf("%s: %q signed %q module %q", text, got.Name, got.Signed, got.Module)
		}
	}
}

func TestMoveIsCheckedAgainstTheLog(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		path, old, new string
	}{
		"wrong signed name": {indexPath, `"signed":"old/lib"`, `"signed":"old/other"`},
		"missing move line": {indexPath, `"moved":`, `"moved":9999`},
		"bad seal":          {"/log/entries/", `"to":"github.com"`, `"to":"gitlab.com"`},
		"no move line":      {indexPath, `"moved":`, `"moved":1,"x":`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := movedHub(t)
			hub.Mutate = func(path string, body []byte) []byte {
				if !strings.HasPrefix(path, test.path) {
					return body
				}

				return []byte(strings.Replace(string(body), test.old, test.new, 1))
			}

			got, err := install(t, hub.Client(), t.TempDir(), "github.com/old/lib@1.0.0")
			if err == nil {
				t.Fatalf("installed %+v", got)
			}
		})
	}
}

func TestMoveLineThatDoesNotGiveTheName(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		want     error
		from, to string
	}{
		"another host":         {fetch.ErrRefused, "", "gitlab.com"},
		"a later kind of move": {fetch.ErrRefused, "someone", "github.com"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := movedHub(t)
			index := hub.Append(t, fmt.Sprintf(
				`{"from":%q,"kind":"move","time":"2026-12-23T14:00:00Z","to":%q}`,
				test.from,
				test.to,
			))
			shown, forged := fmt.Sprintf(
				`"moved":%d`,
				hub.MoveLine,
			), fmt.Sprintf(
				`"moved":%d`,
				index,
			)
			hub.Mutate = func(path string, body []byte) []byte {
				if !strings.HasPrefix(path, indexPath) {
					return body
				}

				return []byte(strings.ReplaceAll(string(body), shown, forged))
			}

			_, err := install(t, hub.Client(), t.TempDir(), "github.com/old/lib@1.0.0")
			if !errors.Is(err, test.want) {
				t.Errorf("got %v, want %v", err, test.want)
			}
		})
	}
}

func TestAnOldLockIsReadAndWrittenWithFullNames(t *testing.T) {
	t.Parallel()

	sum := strings.Repeat("a", 64)
	old := "[[package]]\nname = \"old/lib\"\nversion = \"1.0.0\"\nsha256 = \"" + sum +
		"\"\nindex = 3\ndirect = true\n"

	file, err := lock.Parse([]byte(old))
	if errors.Is(err, lock.ErrFormat) {
		t.Fatalf("an old lock is refused: %v", err)
	}

	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	err = lock.Write(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	again, err := lock.Read(filepath.Clean(dir))
	if err != nil {
		t.Fatal(err)
	}

	row, found := again.Find("github.com/old/lib")
	if !found || row.Signed != "old/lib" || row.Module != "rtly_old_lib" {
		t.Errorf("row %+v found %v", row, found)
	}
}
