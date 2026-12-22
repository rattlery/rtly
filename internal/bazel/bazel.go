// Package bazel keeps MODULE.bazel and .bazelrc in step with rtly.lock.
package bazel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
)

const (
	moduleFile = "MODULE.bazel"
	rcFile     = ".bazelrc"
	centralURL = "https://bcr.bazel.build"
	hubBCR     = "https://rattlery.dev/bcr"
	modulePart = "rtly_"
	filePerm   = 0o644
)

var (
	depCall    = regexp.MustCompile(`(?s)\bbazel_dep\(([^)]*)\)`)
	depLine    = regexp.MustCompile(`(?s)\bbazel_dep\(([^)]*)\)[ \t]*\n?`)
	nameAttr   = regexp.MustCompile(`\bname\s*=\s*"([^"]*)"`)
	versionRef = regexp.MustCompile(`\bversion\s*=\s*"([^"]*)"`)

	ErrPins = errors.New("MODULE.bazel does not match rtly.lock")
)

func IsProject(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, moduleFile))

	return err == nil
}

func ModuleName(pkg string) string {
	return modulePart + strings.ReplaceAll(pkg, "/", "_")
}

func RegistryLines() []string {
	return []string{
		"common --registry=" + hubBCR,
		"common --registry=" + centralURL,
	}
}

func Add(dir, pkg, version string) error {
	path := filepath.Join(dir, moduleFile)

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	err = writeFile(path, setDep(string(raw), ModuleName(pkg), version))
	if err != nil {
		return err
	}

	return ensureLines(filepath.Join(dir, rcFile), RegistryLines())
}

func Remove(dir, pkg string) error {
	path := filepath.Join(dir, moduleFile)

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	return writeFile(path, dropDep(string(raw), ModuleName(pkg)))
}

func DropRegistries(dir string) error {
	return dropLines(filepath.Join(dir, rcFile), RegistryLines())
}

func writeFile(path, text string) error {
	err := os.WriteFile(path, []byte(text), filePerm) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}

	return nil
}

func Check(dir string, file lock.File) error {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	pins := map[string]string{}

	for _, call := range depCall.FindAllStringSubmatch(string(raw), -1) {
		pins[nameOf(call[1])] = pinOf(call[1])
	}

	var bad []string

	anyDirect := slices.ContainsFunc(file.Packages, func(p lock.Package) bool { return p.Direct })

	for _, pkg := range file.Packages {
		if anyDirect && !pkg.Direct {
			continue
		}

		got, found := pins[ModuleName(pkg.Name)]

		if !found {
			bad = append(bad, pkg.Name+" has no bazel_dep")
		} else if got != pkg.Version {
			bad = append(
				bad,
				fmt.Sprintf("%s is pinned to %q, rtly.lock has %s", pkg.Name, got, pkg.Version),
			)
		}
	}

	if len(bad) > 0 {
		return fmt.Errorf("%w: %s", ErrPins, strings.Join(bad, "; "))
	}

	return nil
}

func Unlisted(dir string, pkgs []string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if err != nil {
		return nil
	}

	listed := map[string]bool{}
	for _, pkg := range pkgs {
		listed[ModuleName(pkg)] = true
	}

	var out []string

	for _, call := range depCall.FindAllStringSubmatch(string(raw), -1) {
		name := nameOf(call[1])
		if strings.HasPrefix(name, modulePart) && !listed[name] {
			out = append(out, name)
		}
	}

	return out
}

func pinOf(args string) string {
	match := versionRef.FindStringSubmatch(args)
	if len(match) == 0 {
		return ""
	}

	return match[1]
}

func nameOf(args string) string {
	match := nameAttr.FindStringSubmatch(args)
	if len(match) == 0 {
		return ""
	}

	return match[1]
}

func setDep(text, module, version string) string {
	line := fmt.Sprintf("bazel_dep(name = %q, version = %q)", module, version)
	found := false

	out := depCall.ReplaceAllStringFunc(text, func(call string) string {
		args := depCall.FindStringSubmatch(call)[1]

		if nameOf(args) != module {
			return call
		}

		found = true

		if versionRef.MatchString(args) {
			return versionRef.ReplaceAllLiteralString(call, fmt.Sprintf("version = %q", version))
		}

		return line
	})

	if found {
		return out
	}

	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}

	return out + line + "\n"
}

func dropDep(text, module string) string {
	return depLine.ReplaceAllStringFunc(text, func(call string) string {
		if nameOf(depLine.FindStringSubmatch(call)[1]) == module {
			return ""
		}

		return call
	})
}

func ensureLines(path string, lines []string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	text := string(raw)
	have := map[string]bool{}

	for l := range strings.SplitSeq(text, "\n") {
		have[strings.TrimSpace(l)] = true
	}

	var missing []string

	for _, want := range lines {
		if !have[want] {
			missing = append(missing, want+"\n")
		}
	}

	if len(missing) == 0 {
		return nil
	}

	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	return writeFile(path, text+strings.Join(missing, ""))
}

func dropLines(path string, lines []string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	var kept []string

	for l := range strings.SplitSeq(string(raw), "\n") {
		if !slices.Contains(lines, strings.TrimSpace(l)) {
			kept = append(kept, l)
		}
	}

	return writeFile(path, strings.Join(kept, "\n"))
}
