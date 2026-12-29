package bazel

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/starlark"
)

const singleOverride = "single_version_override"

var (
	overrideLine = regexp.MustCompile(
		`(?s)\b([a-z_]+_override)\s*\(` + starlark.CallArgs + `\)([ \t]*\n)?`,
	)
	moduleAttr = regexp.MustCompile(`\bmodule_name\s*=\s*"[^"]*"`)
)

type override struct {
	kind    string
	module  string
	version string
	plain   bool
	from    int
	end     int
	tail    int
}

func overridesIn(text string) []override {
	code := starlark.Uncommented(text)

	var out []override

	for _, call := range overrideLine.FindAllStringSubmatchIndex(code, -1) {
		args := code[call[4]:call[5]]

		name := moduleRef.FindStringSubmatch(args)
		if name == nil {
			continue
		}

		kind := code[call[2]:call[3]]
		rest := versionRef.ReplaceAllString(moduleAttr.ReplaceAllString(args, ""), "")
		tail := call[1]

		if text[call[5]+1:tail] != code[call[5]+1:tail] {
			tail = call[5] + 1
		}

		out = append(out, override{
			kind: kind, module: name[1], version: pinOf(args),
			plain: kind == singleOverride && strings.Trim(rest, ", \t\r\n") == "",
			from:  call[0], end: call[5] + 1, tail: tail,
		})
	}

	return out
}

func overrideOf(text, module string) (override, bool) {
	for _, got := range overridesIn(text) {
		if got.module == module {
			return got, true
		}
	}

	return override{
		kind: "", module: "", version: "", plain: false, from: 0, end: 0, tail: 0,
	}, false
}

func Overrides(dir string, file lock.File) []string {
	locked := map[string]string{}
	for _, row := range file.Packages {
		locked[row.ModuleName()] = row.Version
	}

	var out []string

	for _, got := range overridesIn(moduleText(dir)) {
		version, found := locked[got.module]
		if !found || !got.plain || got.version != version {
			out = append(out, got.kind+" of "+got.module)
		}
	}

	return out
}

func Held(dir, pkg, version string) bool {
	got, found := overrideOf(moduleText(dir), moduleOf(dir, pkg))

	return found && (!got.plain || got.version == version)
}

func Pin(dir, pkg, version string) (bool, error) {
	module := moduleOf(dir, pkg)
	call := fmt.Sprintf("%s(module_name = %q, version = %q)", singleOverride, module, version)

	return changeModule(dir, func(text string) string {
		got, found := overrideOf(text, module)

		switch {
		case found && (!got.plain || got.version == version):
			return text
		case found:
			return text[:got.from] + call + text[got.end:]
		case text != "" && !strings.HasSuffix(text, "\n"):
			return text + "\n" + call + "\n"
		default:
			return text + call + "\n"
		}
	})
}

func Unpin(dir, pkg, version string) (bool, error) {
	return changeModule(dir, func(text string) string {
		got, found := overrideOf(text, moduleOf(dir, pkg))
		if !found || !got.plain || got.version != version {
			return text
		}

		return text[:got.from] + text[got.tail:]
	})
}

func Asks(dir, pkg string) string {
	for _, call := range depCall.FindAllStringSubmatch(starlark.Uncommented(moduleText(dir)), -1) {
		if nameOf(call[1]) == moduleOf(dir, pkg) {
			return pinOf(call[1])
		}
	}

	return ""
}

// DepVersion is what the bazel_dep of pkg states, and whether there is one.
func DepVersion(dir, pkg string) (string, bool) {
	for _, call := range depCall.FindAllStringSubmatch(starlark.Uncommented(moduleText(dir)), -1) {
		if nameOf(call[1]) == moduleOf(dir, pkg) {
			return pinOf(call[1]), true
		}
	}

	return "", false
}

// Overridden reports an override of the user's own, not the pin rtly writes for locked.
func Overridden(dir, pkg, locked string) bool {
	got, found := overrideOf(moduleText(dir), moduleOf(dir, pkg))

	return found && (!got.plain || got.version != locked)
}

func moduleText(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	return string(raw)
}

func changeModule(dir string, change func(string) string) (bool, error) {
	if !IsProject(dir) {
		return false, nil
	}

	before := moduleText(dir)

	err := rewriteModule(dir, change)

	return moduleText(dir) != before, err
}
