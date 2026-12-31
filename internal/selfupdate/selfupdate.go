// Package selfupdate replaces the running rtly with the newest signed release.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/mod/semver"
)

const (
	DefaultBase = "https://github.com/rattlery/rtly/releases"

	maxSums     = 1 << 20
	maxBinary   = 200 << 20
	maxZip      = 100 << 20
	wait        = 5 * time.Minute
	execPerm    = 0o755
	goosWindows = "windows"
	nixStore    = "/nix/store/"
)

var errNotFound = errors.New("not found")

type missing struct{ error }

func (m missing) Unwrap() []error { return []error{m.error, errNotFound} }

type Options struct {
	HTTP     *http.Client
	Out      io.Writer
	Progress io.Writer
	Base     string
	Version  string
	Path     string
	GOOS     string
	GOARCH   string
	OnDisk   func(version string)
	Keys     []hybrid.PublicKey
}

func Run(ctx context.Context, opts *Options) error {
	files, err := names(opts)
	if err != nil {
		return err
	}

	err = checkBase(opts.Base)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	latest, err := opts.latest(ctx)
	if err != nil {
		return err
	}

	if !Newer(latest, opts.Version) {
		say.Printf(opts.Out, "rtly %s is the newest version.\n", latest)
		opts.onDisk(opts.Version)

		return nil
	}

	err = checkWritable(opts.Path)
	if err != nil {
		return err
	}

	binary, err := opts.download(ctx, latest, files)
	if err != nil {
		return err
	}

	err = Replace(opts.Path, binary, opts.GOOS)
	if err != nil {
		return err
	}

	say.Printf(opts.Out, "Updated rtly %s to %s.\n", opts.Version, latest)

	opts.onDisk(latest)

	if command := managedBy(filepath.Dir(opts.Path)); command != "" {
		say.Printf(opts.Out, "Warning: a package manager installed this rtly and still lists %s. "+
			"Next time update with: %s\n", opts.Version, command)
	}

	return nil
}

func (opts *Options) onDisk(version string) {
	if opts.OnDisk != nil {
		opts.OnDisk(version)
	}
}

func (opts *Options) download(
	ctx context.Context,
	latest string,
	files releaseFiles,
) ([]byte, error) {
	dir := opts.Base + "/download/v" + latest + "/"

	sums, err := opts.signedSums(ctx, dir, latest)
	if err != nil {
		return nil, err
	}

	archive, err := opts.get(ctx, dir+files.archive, maxBinary, opts.Progress)
	if err != nil {
		return nil, err
	}

	err = sums.Check(files.archive, archive)
	if err != nil {
		return nil, fail(
			fetch.ErrVerify,
			files.archive+" does not match the signed checksums.txt: nothing was replaced",
		)
	}

	return extract(archive, files.binary, opts.GOOS)
}

func (opts *Options) signedSums(ctx context.Context, dir, latest string) (release.Sums, error) {
	text, err := opts.get(ctx, dir+"checksums.txt", maxSums, nil)
	if err != nil {
		return nil, err
	}

	sig, err := opts.get(ctx, dir+"checksums.txt.sig", maxSums, nil)
	if errors.Is(err, errNotFound) {
		return nil, fail(
			fetch.ErrVerify,
			"rtly "+latest+" is not signed with the Rattlery release key: nothing was replaced",
		)
	}

	if err != nil {
		return nil, err
	}

	sums, err := release.Verify(opts.Keys, "v"+latest, text, sig)
	if err != nil {
		return nil, fail(
			fetch.ErrVerify,
			"the signature of rtly "+latest+
				" does not verify with the Rattlery release key: nothing was replaced",
		)
	}

	return sums, nil
}

type releaseFiles struct{ archive, binary string }

func fail(kind error, msg string) error {
	return fetch.Fail(kind, msg) //nolint:wrapcheck // worded here
}

func names(opts *Options) (releaseFiles, error) {
	supported := map[string]bool{
		"linux/amd64": true, "linux/arm64": true, "windows/amd64": true,
		"windows/arm64": true, "darwin/amd64": true, "darwin/arm64": true,
	}
	if !supported[opts.GOOS+"/"+opts.GOARCH] {
		return releaseFiles{"", ""}, fail(
			fetch.ErrRefused,
			"there is no rtly release for "+opts.GOOS+" on "+opts.GOARCH,
		)
	}

	if opts.GOOS == goosWindows {
		return releaseFiles{"rtly_windows_" + opts.GOARCH + ".zip", "rtly.exe"}, nil
	}

	return releaseFiles{"rtly_" + opts.GOOS + "_" + opts.GOARCH + ".tar.gz", "rtly"}, nil
}

func checkBase(base string) error {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return fail(fetch.ErrUsage, "RTLY_RELEASES is not a web address: "+base)
	}

	loopback := parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost"
	if parsed.Scheme != "https" && (!loopback || parsed.Scheme != "http") {
		return fail(fetch.ErrUsage, "RTLY_RELEASES must be an https address")
	}

	return nil
}

func checkWritable(path string) error {
	command := managedBy(filepath.Dir(path))
	slashed := filepath.ToSlash(path)

	if command != "" &&
		(strings.Contains(slashed, "/Cellar/") || strings.HasPrefix(slashed, nixStore)) {
		return fail(
			fetch.ErrRefused,
			path+" is managed by a package manager: update rtly with: "+command,
		)
	}

	probe, err := os.CreateTemp(filepath.Dir(path), ".rtly-probe-*")
	if err != nil {
		return fail(
			fetch.ErrRefused,
			path+" cannot be written (installed by a package manager?): update rtly the way you installed it",
		)
	}

	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

// UpdateCommand names the command that updates the rtly at path, empty when none can.
func UpdateCommand(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		path = resolved
	}

	if command := managedBy(filepath.Dir(path)); command != "" {
		return command
	}

	if checkWritable(path) != nil {
		return ""
	}

	return "rtly self update"
}

func managedBy(dir string) string {
	above := filepath.Dir(dir)

	switch {
	case strings.HasPrefix(filepath.ToSlash(dir), nixStore):
		return "nix profile upgrade rtly"
	case holds(above, "INSTALL_RECEIPT.json"):
		return "brew upgrade rtly"
	case holds(dir, "scoop-install.json"),
		holds(dir, "install.json") && holds(dir, "manifest.json"):
		return "scoop update rtly"
	case holds(dir, "rtly.nupkg"), holds(above, "rtly.nupkg"):
		return "choco upgrade rtly"
	default:
		return ""
	}
}

func holds(dir, pattern string) bool {
	entries, _ := os.ReadDir(dir) //nolint:errcheck // the write probe reports it

	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		match, _ := filepath.Match( //nolint:errcheck // a fixed pattern
			strings.ToLower(pattern), strings.ToLower(entry.Name()),
		)

		return match
	})
}

func (opts *Options) client() *http.Client {
	if opts.HTTP != nil {
		return opts.HTTP
	}

	return agent.Client(nil)
}

// Newer tells whether latest is a later version than current. Unlike a package's versions, a
// pre-release of a later version counts as later than an earlier release.
func Newer(latest, current string) bool {
	return current == "dev" || semver.Compare("v"+latest, "v"+strings.TrimPrefix(current, "v")) > 0
}

// Latest returns the newest released version.
func Latest(ctx context.Context, base string) (string, error) {
	opts := new(Options)
	opts.Base = base

	return opts.latest(ctx)
}

func (opts *Options) latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, opts.Base+"/latest", http.NoBody)
	if err != nil {
		return "", fail(fetch.ErrUsage, err.Error())
	}

	client := *opts.client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Do(req)
	if err != nil {
		return "", fail(fetch.ErrNetwork, unreachable(opts.Base, err))
	}

	_ = resp.Body.Close() //nolint:errcheck // a HEAD reply has no body

	_, tag, found := strings.Cut(resp.Header.Get("Location"), "/tag/v")
	if !found || tag == "" {
		return "", fail(fetch.ErrNetwork, "cannot tell which version is the newest release")
	}

	return tag, nil
}

func (opts *Options) get(
	ctx context.Context,
	where string,
	limit int64,
	show io.Writer,
) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, where, http.NoBody)
	if err != nil {
		return nil, fail(fetch.ErrUsage, err.Error())
	}

	resp, err := opts.client().Do(req)
	if err != nil {
		return nil, fail(fetch.ErrNetwork, unreachable(where, err))
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close() //nolint:errcheck // the status is the news

		err = fail(fetch.ErrNetwork, fmt.Sprintf("%s answered %d", where, resp.StatusCode))
		if resp.StatusCode == http.StatusNotFound {
			return nil, missing{err}
		}

		return nil, err
	}

	src := progress.Wrap(resp.Body, show, "Downloading rtly", resp.ContentLength)
	body, readErr := io.ReadAll(io.LimitReader(src, limit+1))

	err = errors.Join(readErr, resp.Body.Close())
	if err != nil {
		return nil, fail(fetch.ErrNetwork, where+": "+err.Error())
	}

	if int64(len(body)) > limit {
		return nil, fail(fetch.ErrVerify, where+" is larger than expected")
	}

	return body, nil
}

func extract(archive []byte, binName, goos string) ([]byte, error) {
	if goos == goosWindows {
		return fromZip(archive, binName)
	}

	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fail(fetch.ErrVerify, "the archive is not readable: "+err.Error())
	}

	reader := tar.NewReader(gz)

	for {
		head, err := reader.Next()
		if err != nil {
			return nil, fail(fetch.ErrVerify, "the archive holds no "+binName)
		}

		if head.Typeflag == tar.TypeReg && filepath.Base(head.Name) == binName {
			return readBinary(reader)
		}
	}
}

func fromZip(archive []byte, binName string) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fail(fetch.ErrVerify, "the archive is not readable: "+err.Error())
	}

	for _, entry := range reader.File {
		if filepath.Base(entry.Name) != binName {
			continue
		}

		src, err := entry.Open()
		if err != nil {
			return nil, fail(fetch.ErrVerify, err.Error())
		}

		out, readErr := readBinary(io.LimitReader(src, maxZip))

		return out, errors.Join(readErr, src.Close())
	}

	return nil, fail(fetch.ErrVerify, "the archive holds no "+binName)
}

func readBinary(src io.Reader) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(src, maxBinary+1))
	if err != nil || len(out) == 0 || len(out) > maxBinary {
		return nil, fail(fetch.ErrVerify, "the binary in the archive is not readable")
	}

	return out, nil
}

func removeLeftovers(path string) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(path)+".old") {
			//nolint:errcheck // one still running stays for a later update
			_ = os.Remove(filepath.Join(filepath.Dir(path), entry.Name()))
		}
	}
}

// Replace puts binary at path, also while the program there is running.
func Replace(path string, binary []byte, goos string) error {
	staged, err := os.CreateTemp(filepath.Dir(path), ".rtly-new-*")
	if err != nil {
		return fail(fetch.ErrRefused, err.Error())
	}

	_, writeErr := staged.Write(binary)

	err = errors.Join(
		writeErr,
		staged.Close(),
		os.Chmod(staged.Name(), execPerm), //nolint:gosec // the new program must be runnable
	)
	if err != nil {
		return errors.Join(fail(fetch.ErrRefused, err.Error()), os.Remove(staged.Name()))
	}

	if goos == goosWindows {
		removeLeftovers(path)

		// Windows cannot delete a running program, so every update needs a name no earlier one holds.
		old := path + ".old" + filepath.Base(staged.Name())

		err = swap.MoveProgram(path, old)
		if err != nil {
			return errors.Join(fail(fetch.ErrRefused, err.Error()), os.Remove(staged.Name()))
		}

		err = swap.MoveProgram(staged.Name(), path)
		if err != nil {
			return errors.Join(
				fail(
					fetch.ErrRefused,
					err.Error(),
				),
				swap.MoveProgram(old, path),
				os.Remove(staged.Name()),
			)
		}

		return nil
	}

	err = swap.MoveProgram(staged.Name(), path)
	if err != nil {
		return errors.Join(fail(fetch.ErrRefused, err.Error()), os.Remove(staged.Name()))
	}

	return nil
}

func unreachable(where string, err error) string {
	return "cannot reach " + where + " (" + hub.Reason(
		err,
	) + "): check your network" + hub.ProxyHint(
		where,
	)
}
