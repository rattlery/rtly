package calls_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/calls"
)

// written lists what stands at each use, and checks that the uses match the rows.
func written(t *testing.T, project map[string]string, found *calls.Found) []string {
	t.Helper()

	out := make([]string, 0, len(found.Uses))

	rows := map[string]int{}

	for _, use := range found.Uses {
		rows[use.Function]++

		if use.Package != library().Name || use.Version != release {
			t.Errorf("use of %s %s", use.Package, use.Version)
		}

		out = append(out, use.File+" ["+project[use.File][use.Start:use.End]+"] "+use.Function)
	}

	for _, used := range found.Used {
		for _, item := range used.Functions {
			if rows[item.Name] != item.Calls {
				t.Errorf("%s has %d uses and %d calls", item.Name, rows[item.Name], item.Calls)
			}
		}
	}

	return out
}

func TestUsesGivePositions(t *testing.T) {
	t.Parallel()

	for name, eol := range map[string]string{"lf": "\n", "crlf": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			code := strings.Join([]string{
				"// acme_lib::sure(1) héllo 🐍",
				"/* acme_lib::bare() */",
				"mod more;",
				"fn main() {",
				`    let é = "acme_lib::sure(1) ü"; acme_lib::sure(1);`,
				`    let r = r#"acme_lib::bare()"#;`,
				"    acme_lib::Table::new().len();",
				"    nobody::here(acme_lib::r#bare());",
				"    ::acme_lib::sure::<u32>(2);",
				"    acme_lib::nothing();",
				"}",
			}, eol)
			project := map[string]string{
				mainFile: code, "src/more.rt": "fn more() { acme_lib::text::trim() }" + eol,
				buildFile: "rattle_binary(name = \"app\")\n",
			}

			found := scan(t, project, library())
			got := written(t, project, &found)
			want := []string{
				"src/main.rt [acme_lib::sure] acme_lib::sure",
				"src/main.rt [acme_lib::Table::new] acme_lib::Table::new",
				"src/main.rt [acme_lib::r#bare] acme_lib::bare",
				"src/main.rt [::acme_lib::sure] acme_lib::sure",
				"src/more.rt [acme_lib::text::trim] acme_lib::text::trim",
			}

			if !slices.Equal(got, want) {
				t.Errorf("uses:\n%s", strings.Join(got, "\n"))
			}
		})
	}
}

func TestUsesReadUnsavedText(t *testing.T) {
	t.Parallel()

	saved := tree(map[string]string{mainFile: "fn main() {}\n"})
	typed := "fn main() { acme_lib::sure(1); acme_lib::bare("

	found, err := calls.Scan(
		calls.Unsaved(saved, map[string]string{mainFile: typed}),
		[]calls.Package{library()},
	)
	if err != nil {
		t.Fatal(err)
	}

	got := written(t, map[string]string{mainFile: typed}, &found)
	want := []string{
		"src/main.rt [acme_lib::sure] acme_lib::sure",
		"src/main.rt [acme_lib::bare] acme_lib::bare",
	}

	if !slices.Equal(got, want) {
		t.Errorf("uses:\n%s", strings.Join(got, "\n"))
	}
}
