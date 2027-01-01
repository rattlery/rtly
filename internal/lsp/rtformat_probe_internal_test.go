//go:build probe

package lsp

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

func squeezed(text string) string {
	return strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "", ",", "").Replace(text)
}

func probed(t *testing.T) map[string]formatText {
	t.Helper()

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, goals.FoundationMarker),
		[]byte("{}"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	out := map[string]formatText{"cargo": cargoFormat(root)}

	for _, name := range []string{"rattle_format", "rattle-fmt"} {
		program, err := exec.LookPath(name)
		if err != nil {
			t.Log("missing", name)

			continue
		}

		out[name] = copyFormat(program)
	}

	return out
}

func TestProbeRecords(t *testing.T) {
	into := os.Getenv("PROBE_OUT")

	for name, run := range probed(t) {
		for _, file := range []string{"messy", "broken"} {
			body, err := os.ReadFile(filepath.Join("testdata", "format", file+".rt"))
			if err != nil {
				t.Fatal(err)
			}

			for ends, text := range map[string]string{
				"lf": string(body), "crlf": strings.ReplaceAll(string(body), "\n", "\r\n"),
			} {
				out, err := run(t.Context(), text)
				said := ""

				if err != nil {
					said = err.Error()
				}

				base := filepath.Join(into, name+"."+file+"."+ends)
				_ = os.WriteFile(base+".out", []byte(out), 0o600)
				_ = os.WriteFile(base+".err", []byte(said), 0o600)
				t.Logf("=== %s %s %s same=%v err=%q\n%q", name, file, ends, out == text, said, out)

				if err == nil {
					again, err := run(t.Context(), out)
					t.Logf("again same=%v err=%v", again == out, err)
				}
			}
		}
	}
}

func TestProbeRealFiles(t *testing.T) {
	var files []string

	_ = filepath.WalkDir(
		os.Getenv("PROBE_REAL"),
		func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".rt") {
				files = append(files, path)
			}

			return nil
		},
	)
	t.Log("real files", len(files))

	step := max(1, len(files)/150)

	for name, run := range probed(t) {
		var tried, changed, failed, unstable, altered int

		for at := 0; at < len(files); at += step {
			body, err := os.ReadFile(files[at])
			if err != nil || len(body) > 200_000 {
				continue
			}

			tried++

			out, err := run(t.Context(), string(body))
			if err != nil {
				failed++

				if failed < 4 {
					t.Log(name, "failed", filepath.Base(files[at]), err)
				}

				continue
			}

			if out != string(body) {
				changed++
			}

			if again, err := run(t.Context(), out); err != nil || again != out {
				unstable++
			}

			if squeezed(out) != squeezed(string(body)) {
				altered++

				if altered < 4 {
					one, two := squeezed(string(body)), squeezed(out)
					at2 := 0
					for at2 < min(len(one), len(two)) && one[at2] == two[at2] {
						at2++
					}

					t.Logf(
						"%s altered %s: %.80q -> %.80q",
						name,
						filepath.Base(files[at]),
						one[max(0, at2-30):],
						two[max(0, at2-30):],
					)
				}
			}
		}

		t.Logf(
			"%s tried=%d changed=%d failed=%d unstable=%d altered=%d",
			name,
			tried,
			changed,
			failed,
			unstable,
			altered,
		)
	}
}

func TestProbeFound(t *testing.T) {
	root := t.TempDir()
	body, err := os.ReadFile(filepath.Join("testdata", "format", "messy.rt"))
	if err != nil {
		t.Fatal(err)
	}

	run, found := findFormatter(root)
	if !found {
		t.Fatal("none found")
	}

	clean, err := run(t.Context(), string(body))
	t.Logf("FOUND official clean=%q err=%v", clean, err)
	_ = os.WriteFile(filepath.Join(os.Getenv("PROBE_OUT"), "found.clean.out"), []byte(clean), 0o600)

	again, err := run(t.Context(), clean)
	t.Logf("FOUND already clean same=%v err=%v", again == clean, err)

	crlfClean := strings.ReplaceAll(clean, "\n", "\r\n")
	again, err = run(t.Context(), crlfClean)
	t.Logf("FOUND crlf clean same=%v err=%v", again == crlfClean, err)

	third, err := exec.LookPath("rattle-fmt")
	if err != nil {
		t.Fatal(err)
	}

	out, err := sameLiterals(copyFormat(third))(t.Context(), string(body))
	t.Logf("FOUND rattle-fmt guarded out=%q err=%v", out, err)
}
