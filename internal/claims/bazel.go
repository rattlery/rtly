package claims

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	bazelTool     = "bazel"
	memorySafe    = "memory safe, no undefined behaviour"
	versionPrefix = "rattle sha256:"
	versionDigits = 16
	tailBytes     = 2000
)

var (
	ErrNoBazel = errors.New(
		"bazel is not on PATH: install the Rattle toolchain; publish needs x86-64 Linux",
	)
	ErrBuild = errors.New("the Bazel build did not prove the package")

	comment    = regexp.MustCompile(`(?m)#.*$`)
	quoted     = regexp.MustCompile(`"([^"]*)"`)
	provedAttr = regexp.MustCompile(`\bproved\s*=\s*(\w+)`)
	pathAttr   = regexp.MustCompile(`\bpath\s*=\s*"([^"]*)"`)
)

type Runner func(ctx context.Context, root string, args ...string) error

type target struct {
	library  string
	tests    []string
	unproved []string
	axioms   []string
	proved   bool
}

func IsBazel(dir string) bool {
	text, err := readBuild(dir)

	return err == nil && len(callBodies(text, "rattle_library")) > 0
}

func ExecBazel(ctx context.Context, root string, args ...string) error {
	path, err := exec.LookPath(bazelTool)
	if err != nil {
		return ErrNoBazel
	}

	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath

	var out bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr = root, &out, &out

	err = cmd.Run()
	if err != nil {
		text := strings.TrimSpace(out.String())
		text = text[max(0, len(text)-tailBytes):]

		return fmt.Errorf("%w: bazel %s: %w: %s", ErrBuild, strings.Join(args, " "), err, text)
	}

	return nil
}

func GatherBazel(ctx context.Context, dir string, run Runner) ([]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBad, err)
	}

	text, err := readBuild(abs)
	if err != nil {
		return nil, err
	}

	pkg, err := parseTarget(text)
	if err != nil {
		return nil, err
	}

	root, err := workspace(abs)
	if err != nil {
		return nil, err
	}

	hash, err := compilerHash(root)
	if err != nil {
		return nil, err
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBad, err)
	}

	label := "//" + strings.TrimPrefix(filepath.ToSlash(rel), ".")

	err = prove(ctx, run, root, label, &pkg)
	if err != nil {
		return nil, err
	}

	listed := filepath.Join(
		root,
		"bazel-bin",
		filepath.FromSlash(rel),
		pkg.library+".verdict.axioms",
	)
	axioms := max(len(pkg.axioms), countAxioms(listed))

	return encode(&Claims{
		Rattlec:         versionPrefix + strings.TrimPrefix(hash, "sha256:")[:versionDigits],
		CompilerHash:    hash,
		Properties:      properties(abs, &pkg),
		UnprovedModules: pkg.unproved,
		Axioms:          axioms,
		Holes:           0,
		ContractShare:   0,
	})
}

func properties(dir string, pkg *target) []Property {
	safe := Property{
		Name:      memorySafe,
		Status:    statusProved,
		Says:      "",
		Scope:     "",
		Covers:    pkg.library,
		Statement: "",
	}

	return append([]Property{safe}, SourceProperties(dir, pkg.library, pkg.axioms, pkg.unproved)...)
}

func prove(ctx context.Context, run Runner, root, label string, pkg *target) error {
	err := run(ctx, root, "build", label+":"+pkg.library)
	if err != nil {
		return err
	}

	for _, name := range pkg.tests {
		err = run(ctx, root, "test", label+":"+name)
		if err != nil {
			return err
		}
	}

	return nil
}

func readBuild(dir string) (string, error) {
	for _, name := range []string{"BUILD.bazel", "BUILD"} {
		raw, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // the package folder
		if err == nil {
			return comment.ReplaceAllString(string(raw), ""), nil
		}
	}

	return "", fmt.Errorf("%w: no BUILD.bazel in %s", ErrBad, dir)
}

func parseTarget(text string) (target, error) {
	libs := callBodies(text, "rattle_library")
	if len(libs) != 1 {
		return target{}, fmt.Errorf("%w: expected one rattle_library, found %d", ErrBad, len(libs))
	}

	pkg := target{
		library:  stringAttr(libs[0], "name"),
		tests:    nil,
		proved:   true,
		unproved: append(listAttr(libs[0], "unproved"), listAttr(libs[0], "unproved_tests")...),
		axioms:   listAttr(libs[0], "axioms"),
	}

	if pkg.library == "" {
		return target{}, fmt.Errorf("%w: the rattle_library has no name", ErrBad)
	}

	match := provedAttr.FindStringSubmatch(libs[0])
	if len(match) > 0 && match[1] != "True" {
		return target{}, fmt.Errorf(
			"%w: proved is not True, so building it proves nothing",
			ErrBuild,
		)
	}

	for _, body := range callBodies(text, "rattle_test") {
		pkg.tests = append(pkg.tests, stringAttr(body, "name"))
	}

	return pkg, nil
}

func callBodies(text, name string) []string {
	var bodies []string

	opener := regexp.MustCompile(`(?:^|[^\w.])` + name + `\(`)

	for _, loc := range opener.FindAllStringIndex(text, -1) {
		end := closing(text, loc[1])
		if end >= 0 {
			bodies = append(bodies, text[loc[1]:end])
		}
	}

	return bodies
}

func closing(text string, start int) int {
	depth, quote := 1, byte(0)

	for idx := start; idx < len(text); idx++ {
		char := text[idx]

		if quote != 0 {
			if char == quote {
				quote = 0
			}

			continue
		}

		if char == '"' || char == '\'' {
			quote = char

			continue
		}

		depth += nesting(char)
		if depth == 0 {
			return idx
		}
	}

	return -1
}

func nesting(char byte) int {
	switch char {
	case '(':
		return 1
	case ')':
		return -1
	default:
		return 0
	}
}

func stringAttr(body, key string) string {
	match := regexp.MustCompile(`\b` + key + `\s*=\s*"([^"]*)"`).FindStringSubmatch(body)
	if match == nil {
		return ""
	}

	return match[1]
}

func listAttr(body, key string) []string {
	match := regexp.MustCompile(`\b` + key + `\s*=\s*\[([^\]]*)\]`).FindStringSubmatch(body)
	if match == nil {
		return []string{}
	}

	items := []string{}
	for _, item := range quoted.FindAllStringSubmatch(match[1], -1) {
		items = append(items, item[1])
	}

	return items
}

func workspace(dir string) (string, error) {
	for cur := dir; ; cur = filepath.Dir(cur) {
		_, err := os.Stat(filepath.Join(cur, "MODULE.bazel"))
		if err == nil {
			return cur, nil
		}

		if filepath.Dir(cur) == cur {
			return "", fmt.Errorf("%w: no MODULE.bazel above %s", ErrBad, dir)
		}
	}
}

func compilerHash(root string) (string, error) {
	module := filepath.Join(root, "MODULE.bazel")

	raw, err := os.ReadFile(module) //nolint:gosec // the workspace file
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBad, err)
	}

	for _, body := range callBodies(comment.ReplaceAllString(string(raw), ""), "local_path_override") {
		match := pathAttr.FindStringSubmatch(body)
		if match == nil || stringAttr(body, "module_name") != "rattle" {
			continue
		}

		binary, readErr := os.ReadFile( //nolint:gosec // the toolchain the workspace names
			filepath.Join(root, filepath.FromSlash(match[1]), "build", "rattle"),
		)
		if readErr != nil {
			return "", fmt.Errorf("hash rattle: %w", readErr)
		}

		sum := sha256.Sum256(binary)

		return "sha256:" + hex.EncodeToString(sum[:]), nil
	}

	return "", fmt.Errorf("%w: MODULE.bazel has no local_path_override for rattle", ErrBad)
}

func countAxioms(path string) int {
	raw, err := os.ReadFile(path) //nolint:gosec // a build output
	if err != nil {
		return 0
	}

	count := 0

	for line := range strings.Lines(string(raw)) {
		if strings.HasPrefix(line, "axiom ") {
			count++
		}
	}

	return count
}
