package config_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/config"
)

// shown lists each entry as its key, its text at the positions and its parts.
func shown(t *testing.T, text string, entries []config.Entry) []string {
	t.Helper()

	out := make([]string, 0, len(entries))

	for _, item := range entries {
		if !strings.HasPrefix(text[item.KeyStart:], item.Key) {
			t.Errorf("key %s is not at %d", item.Key, item.KeyStart)
		}

		out = append(out, strings.TrimSpace(strings.Join(
			[]string{item.Key, text[item.Start:item.End], item.Name, item.Range}, " ")))
	}

	return out
}

func problemLines(t *testing.T, problems []config.Problem) []string {
	t.Helper()

	out := make([]string, 0, len(problems))

	for _, item := range problems {
		if !errors.Is(item.Err, config.ErrFormat) {
			t.Error(item.Err)
		}

		line, _, _ := strings.Cut(
			strings.TrimPrefix(item.Err.Error(), config.ErrFormat.Error()+": "),
			":",
		)
		out = append(out, line)
	}

	return out
}

func TestPositionsOfEveryEntry(t *testing.T) {
	t.Parallel()

	for name, eol := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			text := "\xef\xbb\xbf" + strings.Join([]string{
				"# héllo 🐍 = [\"no\"]",
				`min_tier = "rechecked" # ü`,
				`dependencies = ["github.com/acme/ä@^1.0.0", "github.com/acme/b", # "no"`,
				`    "github.com/acme/c"`,
				"]",
				`  witness_keys = ["k1", "k2"]`,
				"refuse_disputed = true",
			}, eol)

			entries, problems := config.Positions(text)
			want := []string{
				`min_tier "rechecked"`,
				`dependencies "github.com/acme/ä@^1.0.0" github.com/acme/ä ^1.0.0`,
				`dependencies "github.com/acme/b" github.com/acme/b`,
				`dependencies "github.com/acme/c" github.com/acme/c`,
				`witness_keys "k1"`,
				`witness_keys "k2"`,
				"refuse_disputed true",
			}

			if got := shown(t, text, entries); !slices.Equal(got, want) {
				t.Errorf("entries:\n%s", strings.Join(got, "\n"))
			}

			if len(problems) != 0 {
				t.Error(problems)
			}
		})
	}
}

func TestPositionsOfAHalfTypedFile(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		`dependencies = ["github.com/acme/a",`,
		`    "github.com/acme/b@",`,
		`    "github.com/acme/c`,
		`min_tier = "re`,
		"nonsense",
		"<<<<<<< ours",
		`toolchain = "0.1.0"`,
		`witness_keys = ["k1", "k`,
	}, "\r\n")

	entries, problems := config.Positions(text)
	want := []string{
		`dependencies "github.com/acme/a" github.com/acme/a`,
		`dependencies "github.com/acme/b@" github.com/acme/b`,
		`toolchain "0.1.0"`,
		`witness_keys "k1"`,
	}

	if got := shown(t, text, entries); !slices.Equal(got, want) {
		t.Errorf("entries:\n%s", strings.Join(got, "\n"))
	}

	lines := []string{"line 1", "line 4", "line 5", "line 6 is a merge conflict marker", "line 8"}
	if got := problemLines(t, problems); !slices.Equal(got, lines) {
		t.Errorf("problems: %q", got)
	}
}

func TestPositionsProblemEndsAtTheLastCode(t *testing.T) {
	t.Parallel()

	text := "dependencies = [\r\n\"github.com/a/b\",\r\n\r\nmin_tier = \"x\"\r\n"

	_, problems := config.Positions(text)
	if len(problems) != 1 || !strings.HasSuffix(text[:problems[0].End], `",`) {
		t.Errorf("%+v", problems)
	}
}
