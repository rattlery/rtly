package bazel

import (
	"cmp"
	"os"
	"path"
	"regexp"
	"strings"
)

var (
	moduleCall  = regexp.MustCompile(`\bmodule\(([^)]*)\)`)
	extendCall  = regexp.MustCompile(`\b(use_extension|use_repo_rule|register_\w+)\(`)
	replaceCall = regexp.MustCompile(`\b(?:\w+_override|override_repo)\(([^)]*)`)
	targetAttr  = regexp.MustCompile(`\bmodule_name\s*=\s*["']([^"']*)["']`)
	includeCall = regexp.MustCompile(`\binclude\(\s*["']//([^"':]*):([^"']+)["']`)
	devAttr     = regexp.MustCompile(`\bdev_dependency\s*=\s*True\b`)
	textAttr    = regexp.MustCompile(`\b(name|version|repo_name)\s*=\s*["']([^"']*)["']`)
)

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
	got := Module{
		Repo: "", Deps: nil, Extends: extendCall.MatchString(code), Overrides: nil,
	}

	for _, call := range replaceCall.FindAllStringSubmatch(code, -1) {
		var module string
		if found := targetAttr.FindStringSubmatch(call[1]); found != nil {
			module = found[1]
		}

		got.Overrides = append(got.Overrides, module)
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
		raw, err := root.ReadFile(queue[0])
		if err != nil || seen[queue[0]] {
			continue
		}

		seen[queue[0]] = true
		_, _ = text.Write(raw)
		_, _ = text.WriteString("\n")

		for _, call := range includeCall.FindAllStringSubmatch(uncommented(string(raw)), -1) {
			queue = append(queue, path.Join(call[1], call[2]))
		}
	}

	return text.String()
}

func attributes(args string) map[string]string {
	out := map[string]string{}
	for _, found := range textAttr.FindAllStringSubmatch(args, -1) {
		out[found[1]] = found[2]
	}

	return out
}
