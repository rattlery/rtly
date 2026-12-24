package bazel

import (
	"cmp"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	moduleCall = regexp.MustCompile(`\bmodule\(([^)]*)\)`)
	devAttr    = regexp.MustCompile(`\bdev_dependency\s*=\s*True\b`)
	textAttr   = regexp.MustCompile(`\b(name|version|repo_name)\s*=\s*["']([^"']*)["']`)
	// The comments, strings, words and single marks of Starlark.
	lexeme = regexp.MustCompile(`#[^\n]*|"""(?s:.*?)"""|'''(?s:.*?)'''|` +
		`"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|\w+|[^\s\w#]`)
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
	code := uncommented(text)
	got := Module{Repo: "", Deps: nil, Extends: false, Overrides: nil}
	words := tokens(text)

	// Starlark reaches a function only by its name, so any mention counts.
	for i, word := range words {
		switch {
		case word == "use_extension" || word == "use_repo_rule" || strings.HasPrefix(word, "register_"):
			got.Extends = true
		case word == "override_repo" || strings.HasSuffix(word, "_override"):
			got.Overrides = append(got.Overrides, target(words[i+1:]))
		default:
		}
	}

	if call := moduleCall.FindStringSubmatch(code); call != nil {
		attrs := attributes(call[1])
		got.Repo = cmp.Or(attrs["repo_name"], attrs["name"])
	}

	for _, call := range depCall.FindAllStringSubmatch(code, -1) {
		attrs := attributes(call[1])
		if attrs["name"] != "" && !devAttr.MatchString(call[1]) {
			got.Deps = append(got.Deps, Dep{
				Name: attrs["name"], Version: attrs["version"], Repo: attrs["repo_name"],
			})
		}
	}

	return got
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
	return slices.DeleteFunc(lexeme.FindAllString(text, -1), func(token string) bool {
		return strings.HasPrefix(token, "#")
	})
}

// included gives the files that include() names, and false where one cannot be told.
func included(words []string) ([]string, bool) {
	var files []string

	all := true

	for i, word := range words {
		if word != "include" || i > 0 && words[i-1] == "." ||
			i+1 >= len(words) || words[i+1] != "(" {
			continue
		}

		var label string
		if i+2 < len(words) {
			label = unquoted(words[i+2])
		}

		pkg, name, found := strings.Cut(label, ":")
		pkg, main := strings.CutPrefix(pkg, "//")

		if !found || !main || strings.Contains(label, `\`) {
			all = false

			continue
		}

		files = append(files, path.Join(pkg, name))
	}

	return files, all
}

// target is the module_name of the call that words starts with, or empty where it is no plain string.
func target(words []string) string {
	depth := 0

	for i, word := range words {
		switch word {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "module_name":
			if depth == 1 && i+3 < len(words) && words[i+1] == "=" &&
				(words[i+3] == "," || words[i+3] == ")") {
				return unquoted(words[i+2])
			}
		default:
		}

		if depth <= 0 {
			break
		}
	}

	return ""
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
