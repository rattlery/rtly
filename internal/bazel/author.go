package bazel

import (
	"cmp"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/starlark"
)

var (
	devAttr  = regexp.MustCompile(`\bdev_dependency\s*=\s*True\b`)
	textAttr = regexp.MustCompile(`\b(name|version|repo_name)\s*=\s*["']([^"']*)["']`)
)

// unread stands for an include that cannot be followed, which may hide any override.
const unread = "unread_override()"

// Module is what a MODULE.bazel asks of Bazel.
type Module struct {
	Repo string
	Deps []Dep
	// Overrides has the module of each override, empty where it names none.
	Overrides []string
	Extends   bool
}

// Dep is a bazel_dep that is not for development only.
type Dep struct{ Name, Version, Repo string }

// ReadModule reads the text and never evaluates it.
func ReadModule(text string) Module {
	code := starlark.Uncommented(text)
	got := Module{Repo: "", Deps: nil, Extends: false, Overrides: nil}
	words := tokens(text)

	got.mentions(words)

	// Starlark readers differ on whether a CR alone ends a comment, so it may hide an override.
	if strings.Contains(strings.ReplaceAll(text, "\r\n", "\n"), "\r") {
		got.Overrides = append(got.Overrides, "")
	}

	got.Repo = cmp.Or(moduleArg(text, "repo_name"), moduleArg(text, "name"))

	got.Deps = deps(code)

	return got
}

// ModuleStated is the name that module() gives, or empty.
func ModuleStated(text string) string { return moduleArg(text, "name") }

// moduleArg is empty where module() does not state the key or it cannot be told.
func moduleArg(text, key string) string {
	found, err := starlark.ModuleArg(text, key)
	if err != nil {
		return ""
	}

	return found.Text
}

// Starlark reaches a function only by its name, so any mention counts.
func (m *Module) mentions(words []string) {
	for at, word := range words {
		switch {
		case word == "use_extension" || word == "use_repo_rule" || strings.HasPrefix(word, "register_"):
			m.Extends = true
		case word == "override_repo" || strings.HasSuffix(word, "_override"):
			m.Overrides = append(m.Overrides, target(words[at+1:]))
		default:
		}
	}
}

func deps(code string) []Dep {
	var out []Dep

	for _, call := range depCall.FindAllStringSubmatch(code, -1) {
		attrs := attributes(call[1])
		if attrs["name"] != "" && !devAttr.MatchString(call[1]) {
			out = append(out, Dep{
				Name: attrs["name"], Version: attrs["version"], Repo: attrs["repo_name"],
			})
		}
	}

	return out
}

// WholeModule is the MODULE.bazel of dir with the files it includes.
func WholeModule(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only read through

	var text strings.Builder

	seen := map[string]bool{}

	for queue := []string{moduleFile}; len(queue) > 0; queue = queue[1:] {
		if seen[queue[0]] {
			continue
		}

		raw, err := root.ReadFile(queue[0])
		if err != nil {
			_, _ = text.WriteString(unread + "\n")

			continue
		}

		seen[queue[0]] = true
		_, _ = text.Write(raw)
		_, _ = text.WriteString("\n")

		files, all := included(tokens(string(raw)))
		queue = append(queue, files...)

		if !all {
			_, _ = text.WriteString(unread + "\n")
		}
	}

	return text.String()
}

func tokens(text string) []string {
	return slices.DeleteFunc(starlark.Lexeme.FindAllString(text, -1), func(token string) bool {
		return strings.HasPrefix(token, "#")
	})
}

// included gives the files that include() names, and false where one cannot be told.
func included(words []string) ([]string, bool) {
	var files []string

	all := true

	for at := range words {
		if !includes(words, at) {
			continue
		}

		file, found := includedFile(words[at+2:])
		if !found {
			all = false

			continue
		}

		files = append(files, file)
	}

	return files, all
}

// includes tells whether words has a call of include() at this word, not a method of that name.
func includes(words []string, at int) bool {
	return words[at] == "include" && (at == 0 || words[at-1] != ".") &&
		at+1 < len(words) && words[at+1] == "("
}

// includedFile is the file that the label starting words names, and false where it cannot be told.
func includedFile(words []string) (string, bool) {
	if len(words) == 0 {
		return "", false
	}

	label := unquoted(words[0])
	pkg, name, found := strings.Cut(label, ":")
	pkg, main := strings.CutPrefix(pkg, "//")

	return path.Join(pkg, name), found && main && !strings.Contains(label, `\`)
}

// target is the module_name of the call that words starts with, or empty where it is no plain string.
func target(words []string) string {
	depth := 0

	for index, word := range words {
		switch word {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "module_name":
			if value, plain := assigned(words[index+1:]); plain && depth == 1 {
				return value
			}
		default:
		}

		if depth <= 0 {
			break
		}
	}

	return ""
}

// assigned is the string that words give the name before them, when nothing else follows it.
func assigned(words []string) (string, bool) {
	if len(words) < len([]string{"=", "value", ")"}) || words[0] != "=" ||
		words[2] != "," && words[2] != ")" {
		return "", false
	}

	return unquoted(words[1]), true
}

func unquoted(word string) string {
	if len(word) < len(`""`) || word[0] != '"' && word[0] != '\'' {
		return ""
	}

	return word[1 : len(word)-1]
}

func attributes(args string) map[string]string {
	out := map[string]string{}
	for _, found := range textAttr.FindAllStringSubmatch(args, -1) {
		out[found[1]] = found[2]
	}

	return out
}
