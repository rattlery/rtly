package ide_test

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

// probed binds a value's type without letting anything coerce it: the function reads the type from
// the value alone, and only then is it held against the one shown.
const probed = "let _: ::core::marker::PhantomData<%s> = { fn rtly_of<U: ?Sized>(_: &U) -> " +
	"::core::marker::PhantomData<U> { ::core::marker::PhantomData } let at = rtly_of(&%s); at };"

// control is a probe that is wrong on purpose, and wrong only without a coercion: a run that does
// not report it has checked nothing.
const control = "\nfn rtly_control() { let bytes = [0u8; 2]; "

// rounds is how often the probes that name a type out of scope are left out and the rest retried.
const rounds = 4

// TestTypesAgreeWithTheCompiler holds every type shown beside a let against the compiler. It runs
// on Linux with the toolchain, over copies of the folders that RTLY_TYPES_SEEDS and
// RTLY_TYPES_TWIN name. A type that is missing passes, a wrong one fails.
func TestTypesAgreeWithTheCompiler(t *testing.T) {
	t.Parallel()

	roots := []string{os.Getenv("RTLY_TYPES_SEEDS"), os.Getenv("RTLY_TYPES_TWIN")}
	roots = slices.DeleteFunc(roots, func(root string) bool { return root == "" })

	if runtime.GOOS != "linux" || len(roots) == 0 {
		t.Skip("needs Linux, the toolchain and RTLY_TYPES_SEEDS or RTLY_TYPES_TWIN")
	}

	checked := 0
	for _, root := range roots {
		checked += agree(t, root)
	}

	if checked == 0 {
		t.Fatal("no type was checked")
	}
}

type probe struct {
	file, name, want string
	at               int
}

// agree checks one file at a time, so the control of a library never keeps the crates that use it
// from being built. It says how many types were checked.
func agree(t *testing.T, root string) int {
	t.Helper()

	dir := t.TempDir()

	err := os.CopyFS(dir, os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}

	anchor(t, root, dir)

	perFile := map[string][]probe{}
	for _, one := range probesOf(t, root) {
		perFile[one.file] = append(perFile[one.file], one)
	}

	checked := 0

	for _, file := range probedFiles(t, root) {
		if len(perFile[file]) > 0 {
			checked += agreeIn(t, dir, file, perFile[file])
		}
	}

	return checked
}

var localPath = regexp.MustCompile(`path = "(\.[^"]*)"`)

// anchor makes the relative paths of the copy's module file mean what they meant in the root.
func anchor(t *testing.T, root, dir string) {
	t.Helper()

	whole, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "MODULE.bazel")
	write(t, path, localPath.ReplaceAllStringFunc(contents(t, path), func(found string) string {
		return fmt.Sprintf(
			"path = %q",
			filepath.ToSlash(filepath.Join(whole, localPath.FindStringSubmatch(found)[1])),
		)
	}))
}

func agreeIn(t *testing.T, dir, file string, probes []probe) int {
	t.Helper()

	path := filepath.Join(dir, file)
	text := contents(t, path)
	unnamed := map[probe]bool{}

	defer write(t, path, text)

	for range rounds {
		out, lines := writeProbed(text, probes, unnamed)
		write(t, path, out)

		if judge(t, build(t, dir), filepath.ToSlash(file), lines, unnamed) {
			t.Logf("%s: %d types checked, %d not nameable where they stand",
				file, len(probes)-len(unnamed), len(unnamed))

			return len(probes) - len(unnamed)
		}
	}

	t.Fatalf("%s: the names do not resolve after %d rounds", file, rounds)

	return 0
}

func write(t *testing.T, path, text string) {
	t.Helper()

	err := os.WriteFile(path, []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

// probesOf is every type shown beside a let, with the place behind the statement that binds it.
func probesOf(t *testing.T, root string) []probe {
	t.Helper()

	snapshot, err := ide.Open(root).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	var out []probe

	for _, file := range probedFiles(t, root) {
		path := filepath.Join(root, file)
		text := contents(t, path)

		for _, one := range snapshot.LetTypes(path, ide.Span{Start: 0, End: len(text)}) {
			if at := probeSpot(text, one.At); at > 0 {
				out = append(out, probe{file: file, name: one.Name, want: one.Type, at: at})
			}
		}
	}

	return out
}

// probedFiles is the Rattle files of the crates under the folder.
func probedFiles(t *testing.T, root string) []string {
	t.Helper()

	var out []string

	err := filepath.WalkDir( //nolint:gosec // the folder under test
		root,
		func(path string, entry fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case entry.IsDir() && skipped(entry.Name()):
				return filepath.SkipDir
			case !entry.IsDir() && filepath.Ext(path) == ".rt" && filepath.Base(filepath.Dir(path)) == "src":
				out = append(
					out,
					strings.TrimPrefix(path, filepath.Clean(root)+string(filepath.Separator)),
				)

				return nil
			default:
				return nil
			}
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func skipped(name string) bool { return name == ".git" || strings.HasPrefix(name, "bazel-") }

func contents(t *testing.T, path string) string {
	t.Helper()

	text, err := os.ReadFile(path) //nolint:gosec // a file of the folder under test
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

var quoted = regexp.MustCompile(
	`//[^\n]*|r#+"[\s\S]*?"#+|"(?:\\[\s\S]|[^"\\])*"|'(?:\\.[^']*|[^'\\\n])'`,
)

// probeSpot is the place where a statement can follow the binding: behind the semicolon of a
// let, or inside the block of an if let or a while let.
func probeSpot(text string, name ide.Span) int {
	// Strings and comments hold no bracket or semicolon of the code.
	code := quoted.ReplaceAllStringFunc(
		text,
		func(found string) string { return strings.Repeat("_", len(found)) },
	)

	let := strings.LastIndex(code[:name.Start], "let")
	if let < 0 {
		return 0
	}

	before := strings.TrimRight(code[:let], " \t\r\n")

	return statementEnd(code, name.End, strings.HasSuffix(before, "if") ||
		strings.HasSuffix(before, "while") || strings.HasSuffix(before, "&&"))
}

func statementEnd(code string, from int, conditional bool) int {
	depth := 0

	for offset := from; offset < len(code); offset++ {
		switch symbol := code[offset]; {
		case symbol == '{' && conditional && depth == 0, symbol == ';' && depth == 0:
			return offset + 1
		case strings.IndexByte("{([", symbol) >= 0:
			depth++
		case strings.IndexByte("})]", symbol) >= 0:
			depth--
		default:
		}
	}

	return 0
}

// writeProbed is the file with a probe on a line of its own behind each let, and the probe of
// each such line. The control stands on the last line, under the probe with no name.
//
//nolint:gocritic // the names would trip nonamedreturns
func writeProbed(text string, probes []probe, unnamed map[probe]bool) (string, map[int]probe) {
	here := slices.DeleteFunc(slices.Clone(probes), func(one probe) bool { return unnamed[one] })
	slices.SortStableFunc(here, func(one, other probe) int { return one.at - other.at })

	var out strings.Builder

	lines, last := map[int]probe{}, 0
	next := func() int { return strings.Count(out.String(), "\n") + 1 }

	for _, one := range here {
		_, _ = out.WriteString(text[last:one.at] + "\n")
		lines[next()] = one
		_, _ = fmt.Fprintf(&out, probed+"\n", one.want, one.name)
		last = one.at
	}

	_, _ = out.WriteString(text[last:] + control)
	lines[next()] = probe{file: "", name: "", want: "", at: 0}
	_, _ = fmt.Fprintf(&out, probed+" }\n", "[u8]", "bytes")

	return out.String(), lines
}

func build(t *testing.T, dir string) string {
	t.Helper()

	program := os.Getenv("RTLY_TYPES_BAZEL")
	if program == "" {
		program = "bazel"
	}

	command := exec.CommandContext( //nolint:gosec // the tool under test
		t.Context(), program, "build", "--keep_going", "--color=no", "//...")
	command.Dir = dir

	// The control makes the build fail, so its exit says nothing.
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("the build passed with a wrong probe in it: %s", output)
	}

	return string(output)
}

var (
	reportedAt = regexp.MustCompile(`(?m)^(error.*)\n\s*--> (\S+):(\d+):\d+`)
	painted    = regexp.MustCompile("\x1b\\[[0-9;]*m")
)

// outOfScope is the compiler's codes for a name that is not in scope or not public where it stands.
var outOfScope = regexp.MustCompile(`E0412|E0433|E0603|cannot find type`)

// judge fails the test for a wrong type, and says whether every probe was type checked.
func judge(t *testing.T, output, file string, lines map[int]probe, unnamed map[probe]bool) bool {
	t.Helper()

	var wrong []string

	controlled, resolved := false, true

	for number, message := range reports(t, output, file) {
		one, ok := lines[number]

		switch {
		case !ok:
		case one.name == "":
			controlled = true
		case outOfScope.MatchString(message):
			unnamed[one], resolved = true, false
		default:
			wrong = append(
				wrong,
				fmt.Sprintf("%s: %s is not %s: %s", file, one.name, one.want, message),
			)
		}
	}

	if !resolved {
		return false
	}

	if !controlled {
		t.Fatalf("%s: the compiler did not get to the probes:\n%s", file, output)
	}

	for _, one := range wrong {
		t.Error(one)
	}

	return true
}

// reports is the first error the compiler reported on each line of the file.
func reports(t *testing.T, output, file string) map[int]string {
	t.Helper()

	out := map[int]string{}

	for _, found := range reportedAt.FindAllStringSubmatch(painted.ReplaceAllString(output, ""), -1) {
		number, err := strconv.Atoi(found[3])
		if err != nil {
			t.Fatal(err)
		}

		if _, seen := out[number]; !seen && strings.HasSuffix(found[2], file) {
			out[number] = found[1]
		}
	}

	return out
}
