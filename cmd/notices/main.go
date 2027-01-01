// Command notices writes the licence and notice files of everything compiled into a built rtly.
// The release build runs it from the repository root.
package main

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/google/licensecheck"
)

const (
	dirMode = 0o750
	outMode = 0o600
)

var (
	errUsage   = errors.New("usage: notices -bin <program> -out <file>")
	errRefused = errors.New("refused")

	licenceFile = regexp.MustCompile(`(?i)^(un)?(licen[cs]e|copying)([._-].*)?$`)
	noticeFile  = regexp.MustCompile(`(?i)^(notice|patents|copyright|authors)([._-].*)?$`)
)

type collector struct {
	// info reads what a Go program was built from.
	info func(program string) (*debug.BuildInfo, error)
	// download answers like "go mod download -json".
	download func(ctx context.Context, module string) ([]byte, error)
	// root is the folder of the module that the program was built from.
	root string
}

func main() {
	err := run(context.Background(), os.Args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "notices:", err)

		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("notices", flag.ContinueOnError)
	bin := flags.String("bin", "", "built program")
	out := flags.String("out", "", "file to write")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	if *bin == "" || *out == "" {
		return errUsage
	}

	// Outside any module, so that the downloads change no go.mod or go.sum.
	empty, err := os.MkdirTemp("", "notices-*")
	if err != nil {
		return fmt.Errorf("temp folder: %w", err)
	}

	defer func() { _ = os.RemoveAll(empty) }() //nolint:errcheck // it stays empty

	job := collector{info: buildinfo.ReadFile, download: goDownload(empty), root: "."}

	text, err := job.notices(ctx, *bin)
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(*out), dirMode)
	if err != nil {
		return fmt.Errorf("output folder: %w", err)
	}

	err = os.WriteFile(*out, []byte(text), outMode)
	if err != nil {
		return fmt.Errorf("write notices: %w", err)
	}

	return nil
}

func goDownload(dir string) func(context.Context, string) ([]byte, error) {
	return func(ctx context.Context, module string) ([]byte, error) {
		//nolint:gosec // module names come from the program that was just built
		cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", module)
		cmd.Dir, cmd.Stderr = dir, os.Stderr

		said, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go mod download: %w", err)
		}

		return said, nil
	}
}

// notices has the licence and notice files of everything that is compiled into the program.
func (c collector) notices(ctx context.Context, program string) (string, error) {
	info, err := c.info(program)
	if err != nil {
		return "", fmt.Errorf("build info: %w", err)
	}

	var out strings.Builder

	// A build from a checkout has no version anyone can fetch, so its own files are read here.
	info.Main.Version = ""

	err = addNotices(&out, c.root, &info.Main, true)
	if err != nil {
		return "", err
	}

	goVersion, _, _ := strings.Cut(info.GoVersion, " ")
	// The toolchain module has the licence of the standard library and runtime that were used.
	var std debug.Module

	std.Path, std.Version = "golang.org/toolchain", "v0.0.1-"+goVersion+".linux-amd64"

	folder, err := c.source(ctx, &std)
	if err != nil {
		return "", err
	}

	// The toolchain holds far more than what is compiled in, so only its top folder counts.
	err = addNotices(&out, folder, &std, true)
	if err != nil {
		return "", err
	}

	for _, module := range info.Deps {
		if module.Replace != nil {
			module = module.Replace
		}

		folder, err = c.source(ctx, module)
		if err != nil {
			return "", err
		}

		err = addNotices(&out, folder, module, false)
		if err != nil {
			return "", err
		}
	}

	return out.String(), nil
}

// source downloads a module, which go checks against the checksum database, and compares the
// checksum with the one in the program.
func (c collector) source(ctx context.Context, module *debug.Module) (string, error) {
	name := module.Path + "@" + module.Version

	said, err := c.download(ctx, name)
	if err != nil {
		return "", fmt.Errorf("%w: no source for %s: %w", errRefused, name, err)
	}

	var got struct {
		Dir string `json:"Dir"` //nolint:tagliatelle // go's field name
		Sum string `json:"Sum"` //nolint:tagliatelle // go's field name
	}

	err = json.Unmarshal(said, &got)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}

	if module.Sum != "" && got.Sum != module.Sum {
		return "", fmt.Errorf("%w: %s has checksum %s, the program was built with %s",
			errRefused, name, got.Sum, module.Sum)
	}

	return got.Dir, nil
}

// addNotices takes every licence file of a module, since parts of it can have their own.
func addNotices(out *strings.Builder, folder string, module *debug.Module, topOnly bool) error {
	files := os.DirFS(folder)

	names, err := noticeFiles(files, topOnly)
	if err != nil {
		return fmt.Errorf("%s: %w", module.Path, err)
	}

	found := false

	for _, name := range names {
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("%s: %w", module.Path, err)
		}

		if licenceFile.MatchString(path.Base(name)) {
			err = check(text)
			if err != nil {
				return fmt.Errorf("%s: %s: %w", module.Path, name, err)
			}

			found = true
		}

		title := strings.TrimSpace(module.Path + " " + module.Version)
		fmt.Fprintf(out, "%s: %s\n\n%s\n\n", title, name, text)
	}

	if !found {
		return fmt.Errorf("%w: %s has no licence file to ship", errRefused, module.Path)
	}

	return nil
}

func wanted(name string) bool {
	return licenceFile.MatchString(name) || noticeFile.MatchString(name)
}

func noticeFiles(files fs.FS, topOnly bool) ([]string, error) {
	var names []string

	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && name != "." && (topOnly || entry.Name() == "testdata"):
			return fs.SkipDir
		case entry.IsDir() || path.Ext(name) == ".go":
			return nil
		}

		if wanted(entry.Name()) {
			names = append(names, name)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}

	return names, nil
}

func check(text []byte) error {
	// Each asks for no more than its text. CC-BY-4.0 covers documents only, in the MCP SDK's file.
	// MPL and others that ask for more stay out, so that packing stops and someone looks.
	allowed := []string{"Apache-2.0", "MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC", "CC-BY-4.0"}

	matches := licensecheck.Scan(text).Match
	if len(matches) == 0 {
		return fmt.Errorf("%w: unknown licence", errRefused)
	}

	for _, match := range matches {
		if !slices.Contains(allowed, match.ID) {
			return fmt.Errorf("%w: under %s, which may not ship", errRefused, match.ID)
		}
	}

	return nil
}
