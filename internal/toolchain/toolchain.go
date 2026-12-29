// Package toolchain installs the Rattle toolchain published as a normal package.
package toolchain

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	Platform = "x86_64-linux"
	Package  = "github.com/rattlery/rattle-toolchain"

	hashPrefix  = "sha256:"
	infoFile    = "toolchain.json"
	packageFile = ".package"
	idLength    = 16
	dirPerm     = swap.DirPerm
	filePerm    = swap.FilePerm
	maxInfo     = 1 << 20
)

var (
	ErrUnsupported = errors.New("the toolchain runs on x86-64 Linux with AVX2 only")
	ErrVerify      = errors.New("verification failed")
	ErrNetwork     = errors.New("network error")
	ErrRefused     = errors.New("the toolchain is not available")
	ErrUsage       = errors.New("bad toolchain request")
	ErrNoWorkspace = errors.New(
		"this version builds with Bazel, and the installed toolchain has no " +
			"Bazel workspace. rtly toolchain install gets the newest toolchain",
	)

	hashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

type Info struct {
	Std          *StdLib `json:"std"`
	Source       string  `json:"source"`
	Commit       string  `json:"commit"`
	Tree         string  `json:"tree"`
	Platform     string  `json:"platform"`
	RattleSHA256 string  `json:"rattle"`
	AnttSHA256   string  `json:"antt"`
	Epoch        int64   `json:"sourceDateEpoch"`
}

type Marker struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type Options struct {
	Hub           *fetch.Client
	Out           io.Writer
	Progress      io.Writer
	Dir           string
	Root          string
	Pin           string
	Cpuinfo       string
	GOOS          string
	GOARCH        string
	Search        string
	OverridePath  string
	Workspace     string
	JSON          bool
	NeedsOverride bool
}

func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf(
			"%w: no home folder to install into: set HOME (USERPROFILE on Windows) and run again: %w",
			ErrRefused,
			err,
		)
	}

	return filepath.Join(home, ".rattle"), nil
}

// Workspace returns the rattle module that install made for the toolchain now linked.
func Workspace(root string) (string, error) {
	if agent.LocalCompiler() {
		return "", ErrNoWorkspace
	}

	path, err := linkedWorkspace(root, toolRattle)
	if err != nil {
		return linkedWorkspace(root, toolAntt)
	}

	return path, nil
}

// Own is bin/<tool> under root when it is there and is not a link install made, else empty.
func Own(root, tool string) string {
	path := filepath.Join(root, "bin", tool)

	_, err := os.Lstat(path)
	if err != nil {
		return ""
	}

	target, err := os.Readlink(path)
	if err == nil &&
		strings.HasPrefix(target, filepath.Join(root, "toolchains")+string(filepath.Separator)) {
		return ""
	}

	return path
}

func linkedWorkspace(root, tool string) (string, error) {
	linked, err := filepath.EvalSymlinks(filepath.Join(root, "bin", tool))
	if err != nil {
		return "", ErrNoWorkspace
	}

	slot := filepath.Dir(filepath.Dir(linked))

	data, err := os.ReadFile(filepath.Join(slot, packageFile)) //nolint:gosec // our own folder
	if err != nil {
		return "", ErrNoWorkspace
	}

	var marker Marker

	err = json.Unmarshal(data, &marker)

	sum := strings.TrimPrefix(marker.SHA256, hashPrefix)
	if err != nil || len(sum) < idLength {
		return "", ErrNoWorkspace
	}

	path := filepath.Join(root, "workspaces", sum[:idLength], "rattle")

	_, err = os.Stat(filepath.Join(path, "MODULE.bazel"))
	if err != nil {
		return "", ErrNoWorkspace
	}

	return path, nil
}

// CheckPlatform tells why the toolchain cannot run on this machine.
func CheckPlatform(goos, goarch, cpuinfo string) error {
	if goos != "linux" || goarch != "amd64" {
		return fmt.Errorf("%w: this machine is %s/%s", ErrUnsupported, goos, goarch)
	}

	data, err := os.ReadFile(cpuinfo) //nolint:gosec // /proc/cpuinfo
	if err != nil {
		return fmt.Errorf("%w: cannot read the CPU flags: %w", ErrUnsupported, err)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "flags") && slices.Contains(strings.Fields(line), "avx2") {
			return nil
		}
	}

	return fmt.Errorf("%w: this CPU has no AVX2", ErrUnsupported)
}

func hubError(err error) error {
	switch {
	case errors.Is(err, fetch.ErrVerify):
		return fmt.Errorf("%w: %w", ErrVerify, err)
	case errors.Is(err, fetch.ErrNetwork):
		return unreached{err}
	default:
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
}

// unreached is ErrNetwork in the words of the host that failed.
type unreached struct{ error }

func (u unreached) Unwrap() []error { return []error{ErrNetwork, u.error} }

func readInfo(root string) (*Info, error) {
	//nolint:gosec // inside the folder rtly just unpacked
	file, err := os.Open(filepath.Join(root, infoFile))
	if err != nil {
		return nil, fmt.Errorf("%w: the package holds no %s", ErrVerify, infoFile)
	}

	data, readErr := io.ReadAll(io.LimitReader(file, maxInfo))

	err = errors.Join(readErr, file.Close())
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrVerify, infoFile, err)
	}

	info := new(Info)

	err = json.Unmarshal(data, info)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrVerify, infoFile, err)
	}

	if info.Platform != Platform ||
		!hashPattern.MatchString(info.RattleSHA256) || !hashPattern.MatchString(info.AnttSHA256) {
		return nil, fmt.Errorf("%w: %s is not for %s", ErrVerify, infoFile, Platform)
	}

	return info, nil
}

func Install(ctx context.Context, opts *Options) error {
	if agent.LocalCompiler() {
		return errOwnOnly
	}

	err := CheckPlatform(opts.GOOS, opts.GOARCH, opts.Cpuinfo)
	if err != nil {
		return err
	}

	text := Package
	if opts.Pin != "" {
		text += "@" + opts.Pin
	}

	_, err = fetch.ParseSpec(text)
	if err != nil {
		return fmt.Errorf(
			"%w: rtly.toml pins the toolchain to %q, which is not a version: "+
				"run rtly info github.com/rattlery/rattle-toolchain for the newest version, then rtly toolchain pin <version>",
			ErrUsage,
			opts.Pin,
		)
	}

	opts.Hub.AnyTier = true

	opts.Hub.Have = func(sum string) bool { return intact(opts.Root, sum) != "" }

	got, err := opts.Hub.Fetch(ctx, opts.Dir, text)
	if err != nil {
		return hubError(err)
	}

	if got.Yanked {
		return fmt.Errorf(
			"%w: %s %s is yanked: run rtly info %s for the newest version, then rtly toolchain pin <version>",
			ErrRefused,
			Package,
			got.Version,
			Package,
		)
	}

	return opts.unpack(&got)
}

// An interrupted install leaves its work folder, and a fresh one may be another install's.
func sweep(parent string) {
	left, err := filepath.Glob(filepath.Join(parent, workPrefix+"*"))
	if err != nil {
		return
	}

	for _, dir := range left {
		info, err := os.Stat(dir)
		if err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.RemoveAll(dir) //nolint:errcheck // the next install tries again
		}
	}
}

const statusInstalled = "installed"

func (opts *Options) unpack(got *fetch.Fetched) (err error) {
	parent := filepath.Join(opts.Root, "toolchains")

	err = os.MkdirAll(parent, dirPerm)
	if err != nil {
		return unwritable(parent, err)
	}

	sweep(parent)

	work, err := os.MkdirTemp(parent, workPrefix)
	if err != nil {
		return unwritable(parent, err)
	}

	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()

	if got.Data == nil {
		return opts.reuse(got, work)
	}

	stage := filepath.Join(work, "unpacked")

	opts.step("Unpacking toolchain " + got.Version + " ...")

	err = fetch.Extract(got.Data, stage)
	if err != nil {
		return hubError(err)
	}

	info, err := readInfo(stage)
	if err != nil {
		return err
	}

	opts.step("Checking its files ...")

	err = checkFiles(stage, info)
	if err != nil {
		return err
	}

	space, err := opts.workspace(stage, work, got.SHA256)
	if err != nil {
		return err
	}

	slot := filepath.Join(parent, strings.TrimPrefix(info.AnttSHA256, hashPrefix)[:idLength])

	done, err := place(stage, slot, work, got)
	if err != nil {
		return err
	}

	remember(opts.Root, slot, space, got.SHA256)

	return opts.finish(work, slot, space, got.Version, done)
}

// reuse takes the installed copy that intact found, so that nothing is downloaded or unpacked.
func (opts *Options) reuse(got *fetch.Fetched, work string) error {
	slot := intact(opts.Root, got.SHA256)
	if slot == "" {
		return fmt.Errorf(
			"%w: the installed toolchain changed during the run: run it again",
			ErrRefused,
		)
	}

	space := filepath.Join(spaceDir(opts.Root, got.SHA256), "rattle")

	_, err := os.Stat(filepath.Join(space, "MODULE.bazel"))
	if err != nil {
		space = ""
	}

	err = writeMarker(slot, got)
	if err != nil {
		return err
	}

	return opts.finish(work, slot, space, got.Version, "already installed")
}

func (opts *Options) step(line string) {
	if opts.Progress != nil {
		say.Printf(opts.Progress, "%s\n", line)
	}
}

func spaceDir(root, sum string) string {
	return filepath.Join(root, "workspaces", strings.TrimPrefix(sum, hashPrefix)[:idLength])
}

// The marker names the workspace, so it is written also when a new release ships the same programs.
func place(stage, target, work string, got *fetch.Fetched) (string, error) {
	_, err := os.Stat(target)
	if err != nil {
		err = writeMarker(stage, got)
		if err != nil {
			return "", err
		}

		err = move(stage, target)
		if err != nil {
			return "", unwritable(filepath.Dir(target), err)
		}

		return statusInstalled, nil
	}

	before := readMarker(target).SHA256

	if same(stage, target) {
		status := "already installed"
		if before != got.SHA256 {
			status = statusInstalled
		}

		return status, writeMarker(target, got)
	}

	err = writeMarker(stage, got)
	if err != nil {
		return "", err
	}

	err = replace(stage, target, filepath.Join(work, "old"))
	if err != nil {
		return "", unwritable(filepath.Dir(target), err)
	}

	if before == got.SHA256 {
		return "repaired", nil
	}

	return statusInstalled, nil
}

func replace(source, target, aside string) error {
	err := os.Rename(target, aside)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("move the old copy aside: %w", err)
	}

	return move(source, target)
}

// move renames source to target. Another rtly may have put the same content there first.
func move(source, target string) error {
	err := os.Rename(source, target)
	if err == nil {
		return nil
	}

	_, statErr := os.Stat(target)
	if statErr == nil {
		return nil
	}

	return fmt.Errorf("rename: %w", err)
}

func unwritable(dir string, err error) error {
	return fetch.Fail(ErrRefused, fmt.Sprintf( //nolint:wrapcheck // worded by fetch
		"could not write the toolchain to %s: %v. Free the space or fix the permission, "+
			"then run: rtly toolchain install", dir, err,
	))
}

func writeMarker(root string, got *fetch.Fetched) error {
	data, err := json.Marshal(Marker{Name: got.Name, Version: got.Version, SHA256: got.SHA256})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	err = os.WriteFile(filepath.Join(root, packageFile), data, filePerm)
	if err != nil {
		return unwritable(root, err)
	}

	return nil
}

func checkFiles(root string, info *Info) error {
	for path, want := range map[string]string{
		"bin/rattle": info.RattleSHA256,
		"bin/antt":   info.AnttSHA256,
	} {
		got, err := fileSum(filepath.Join(root, path))
		if err != nil || hashPrefix+got != want {
			return fmt.Errorf("%w: %s does not match %s", ErrVerify, path, infoFile)
		}
	}

	return nil
}

func fileSum(path string) (string, error) {
	file, err := os.Open(path) //nolint:gosec // a path inside the folder rtly just unpacked
	if err != nil {
		return "", fmt.Errorf("open: %w", err)
	}

	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)

	err = errors.Join(copyErr, file.Close())
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

type result struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Dir     string `json:"dir"`
	Bin     string `json:"bin"`
	Path    string `json:"path"`

	Workspace string `json:"workspace"`
}

func (opts *Options) finish(work, dir, space, version, what string) error {
	binDir := filepath.Join(opts.Root, "bin")

	err := os.MkdirAll(binDir, dirPerm)
	if err != nil {
		return unwritable(binDir, err)
	}

	opts.Workspace = space
	if space != "" {
		// Only rtly toolchain list reads it, so a failure costs a name there.
		_ = os.WriteFile( //nolint:errcheck // a missing name only
			filepath.Join(filepath.Dir(space), versionFile), []byte(version), filePerm,
		)
	}

	linked, err := opts.linkTools(dir, work)
	if err != nil {
		return err
	}

	res := result{
		Status:  what,
		Version: version,
		Dir:     dir,
		Bin:     binDir,
		Path:    "export PATH=\"" + binDir + ":$PATH\"",

		Workspace: space,
	}

	if opts.JSON {
		data, marshalErr := json.Marshal(res)
		if marshalErr != nil {
			return fmt.Errorf("%w: %w", ErrRefused, marshalErr)
		}

		say.Printf(say.Raw(opts.Out), "%s\n", data)

		return nil
	}

	say.Printf(
		opts.Out,
		"Toolchain %s %s in %s.\nLinked %s in %s.\n",
		version, what, dir, strings.Join(linked, " and "), binDir,
	)

	if !slices.Contains(filepath.SplitList(opts.Search), binDir) {
		say.Printf(opts.Out, "To run rattle or antt yourself, or to publish a package that builds "+
			"without Bazel, add them to your PATH:\n  %s\n", res.Path)
	}

	if res.Workspace != "" && opts.NeedsOverride {
		say.Printf(
			opts.Out,
			"To run bazel yourself here, add this to MODULE.bazel (rtly publish does not need it):\n"+
				"  local_path_override(module_name = \"rattle\", path = \"%s\")\n",
			cmp.Or(opts.OverridePath, res.Workspace),
		)
	}

	return nil
}

// linkTools links the programs in dir into bin and leaves the user's own files.
func (opts *Options) linkTools(dir, work string) ([]string, error) {
	var linked []string

	for _, tool := range []string{toolRattle, toolAntt} {
		if Own(opts.Root, tool) != "" {
			continue
		}

		err := link(filepath.Join(dir, "bin", tool), filepath.Join(opts.Root, "bin", tool), work)
		if err != nil {
			return nil, err
		}

		linked = append(linked, tool)
	}

	return linked, nil
}

// Bazel builds from a copy, so nothing is ever written into the checked slot.
func (opts *Options) workspace(stage, work, sum string) (string, error) {
	src := filepath.Join(stage, "src")

	_, err := os.Stat(filepath.Join(src, "rattle", "MODULE.bazel"))
	if err != nil {
		return "", nil //nolint:nilerr // a version without a workspace
	}

	dir := spaceDir(opts.Root, sum)
	fresh := filepath.Join(work, "workspace")

	opts.step("Copying the Bazel workspace ...")

	err = os.CopyFS(fresh, os.DirFS(src))
	if err == nil {
		err = copyProgram(
			filepath.Join(stage, "bin", "rattle"),
			filepath.Join(fresh, "rattle", "build", "rattle"),
		)
	}

	if err == nil {
		err = os.MkdirAll(filepath.Dir(dir), dirPerm)
	}

	if err == nil && !same(fresh, dir) {
		err = replace(fresh, dir, filepath.Join(work, "old-workspace"))
	}

	if err != nil {
		return "", fmt.Errorf("%w: the Bazel workspace: %w", ErrRefused, err)
	}

	return filepath.Join(dir, "rattle"), nil
}

func copyProgram(source, target string) error {
	data, err := os.ReadFile(source) //nolint:gosec // inside the folder rtly just unpacked
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	err = os.MkdirAll(filepath.Dir(target), dirPerm)
	if err != nil {
		return fmt.Errorf("make folder: %w", err)
	}

	err = os.WriteFile(target, data, dirPerm) //nolint:gosec // a program has to be executable
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

// work is this run's own folder, so two installs never share the half made link.
func link(target, path, work string) error {
	next := filepath.Join(work, filepath.Base(path)+".link")

	err := os.Symlink(target, next)
	if err == nil {
		err = os.Rename(next, path)
	}

	// Another rtly may have made the same link first.
	now, readErr := os.Readlink(path)
	if readErr == nil && now == target {
		return nil
	}

	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	return nil
}
