package claims

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/recheck"
)

const moduleMode = 0o600

// Binary is a program target of a package.
type Binary struct {
	Dir, Name string
	// Sample is set for a program in a test, example or benchmark folder.
	Sample bool
}

func (b Binary) Label() string { return "//" + b.Dir + ":" + b.Name }

// Path is where Bazel leaves the program, under the workspace.
func (b Binary) Path() string { return path.Join("bazel-bin", b.Dir, b.Name) }

// Querier runs a Bazel command and returns what it prints.
type Querier func(ctx context.Context, root string, args ...string) ([]byte, error)

type queried struct {
	Rule queriedRule `json:"rule"`
}

type queriedRule struct {
	Name      string   `json:"name"`
	RuleInput []string `json:"ruleInput"`
}

// Binaries asks Bazel for the program rules of the package in root. A binary that another one is made from,
// such as the input of a strip rule, is not a program of its own.
func Binaries(ctx context.Context, query Querier, root string) ([]Binary, error) {
	comp, err := installed()
	if err != nil {
		return nil, err
	}

	args := slices.Concat(
		[]string{"query", "--keep_going", "--noshow_progress", "--output=streamed_jsonproto"},
		comp.flags,
		[]string{`kind("_binary rule$", //...)`},
	)

	out, queryErr := query(ctx, root, args...)

	found, err := readQuery(out)
	if len(found) == 0 && queryErr != nil {
		return nil, queryErr
	}

	return found, err
}

func readQuery(out []byte) ([]Binary, error) {
	var rules []queried

	used := map[string]bool{}
	lines := json.NewDecoder(bytes.NewReader(out))

	for {
		var next queried

		err := lines.Decode(&next)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("read what bazel query printed: %w", err)
		}

		rules = append(rules, next)

		for _, input := range next.Rule.RuleInput {
			used[input] = true
		}
	}

	var found []Binary

	for _, rule := range rules {
		dir, name, ok := strings.Cut(strings.TrimPrefix(rule.Rule.Name, "@@"), ":")
		if !ok || used[rule.Rule.Name] {
			continue
		}

		dir = strings.TrimPrefix(dir, "//")
		found = append(found, Binary{Dir: dir, Name: name, Sample: sample(dir) || benchmark(dir)})
	}

	slices.SortFunc(found, func(a, b Binary) int { return strings.Compare(a.Label(), b.Label()) })

	return found, nil
}

func benchmark(dir string) bool {
	return slices.ContainsFunc(strings.Split(dir, "/"), func(part string) bool {
		return part == "bench" || part == "benches" || part == "benchmark"
	})
}

// EnsureModule gives a package without a MODULE.bazel the one the checker would build it under.
func EnsureModule(root string) error {
	comp, err := installed()
	if err != nil {
		return err
	}

	file := filepath.Join(root, moduleFile)

	_, err = os.Stat(file)
	if !errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	_, rattle, _ := strings.Cut(comp.flags[0], "rattle=")

	err = os.WriteFile(file, recheck.BazelModule(rattle), moduleMode)
	if err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}

	return nil
}

// BuildBinary builds one program with the installed toolchain, whatever the package's override says.
func BuildBinary(ctx context.Context, run Runner, root string, program Binary) error {
	comp, err := installed()
	if err != nil {
		return err
	}

	return run(
		ctx,
		root,
		slices.Concat([]string{"build"}, comp.flags, []string{program.Label()})...)
}
