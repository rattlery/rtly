// Package toolchain installs the signed Rattle toolchain bundle.
package toolchain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/say"
)

const (
	DefaultBase = "https://github.com/rattlery/toolchain/releases"
	Platform    = "x86_64-linux"

	manifestFile   = "manifest.json"
	sumsFile       = "SHA256SUMS"
	provenanceFile = "provenance.sigstore.json"
	maxSmall       = 1 << 20
	maxBundle      = 1 << 30
	smallWait      = 30 * time.Second
	bundleWait     = 15 * time.Minute
	idLength       = 16
)

var (
	ErrUnsupported = errors.New("the toolchain runs on x86-64 Linux with AVX2 only")
	ErrVerify      = errors.New("verification failed")
	ErrNetwork     = errors.New("network error")
	ErrRefused     = errors.New("the release is not available")
	ErrUsage       = errors.New("bad toolchain version")

	versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	namePattern    = regexp.MustCompile(`^rattle-toolchain-[0-9a-f]{12}-x86_64-linux$`)
	hashPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type Manifest struct {
	Name         string `json:"name"`
	Source       string `json:"source"`
	Commit       string `json:"commit"`
	Tree         string `json:"tree"`
	Platform     string `json:"platform"`
	RattleSHA256 string `json:"rattleSha256"`
	AnttSHA256   string `json:"anttSha256"`
	BundleSHA256 string `json:"bundleSha256"`
	BundleBytes  int64  `json:"bundleBytes"`
	Epoch        int64  `json:"sourceDateEpoch"`
}

type Verifier interface {
	Verify(ctx context.Context, bundle []byte, sha256Hex string) error
}

type Options struct {
	HTTP     *http.Client
	Verifier Verifier
	Out      io.Writer
	Base     string
	Version  string
	Root     string
	Cpuinfo  string
	GOOS     string
	GOARCH   string
}

func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w: no home folder: %w", ErrRefused, err)
	}

	return filepath.Join(home, ".rattle"), nil
}

func checkPlatform(opts *Options) error {
	if opts.GOOS != "linux" || opts.GOARCH != "amd64" {
		return fmt.Errorf("%w: this machine is %s/%s", ErrUnsupported, opts.GOOS, opts.GOARCH)
	}

	data, err := os.ReadFile(opts.Cpuinfo)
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

func releaseURL(base, version, file string) string {
	base = strings.TrimRight(base, "/")
	if version == "" {
		return base + "/latest/download/" + file
	}

	return base + "/download/v" + version + "/" + file
}

func (opts *Options) client() *http.Client {
	if opts.HTTP != nil {
		return opts.HTTP
	}

	return &http.Client{Transport: nil, CheckRedirect: nil, Jar: nil, Timeout: 0}
}

func (opts *Options) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smallWait)
	defer cancel()

	resp, err := opts.open(ctx, url)
	if err != nil {
		return nil, err
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))

	err = errors.Join(readErr, resp.Body.Close())
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNetwork, url, err)
	}

	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrVerify, url, limit)
	}

	return body, nil
}

func (opts *Options) open(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUsage, err)
	}

	resp, err := opts.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNetwork, url, err)
	}

	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}

	closeErr := resp.Body.Close()
	kind := ErrRefused

	if resp.StatusCode >= http.StatusInternalServerError {
		kind = ErrNetwork
	}

	return nil, fmt.Errorf("%w: %s answered %d%w", kind, url, resp.StatusCode, closeErr)
}

func parseManifest(data []byte) (*Manifest, error) {
	man := new(Manifest)

	err := json.Unmarshal(data, man)
	if err != nil {
		return nil, fmt.Errorf("%w: manifest.json: %w", ErrVerify, err)
	}

	switch {
	case !namePattern.MatchString(man.Name), man.Platform != Platform:
		return nil, fmt.Errorf(
			"%w: manifest.json names %q for %q",
			ErrVerify,
			man.Name,
			man.Platform,
		)
	case !hashPattern.MatchString(man.RattleSHA256), !hashPattern.MatchString(man.AnttSHA256),
		!hashPattern.MatchString(man.BundleSHA256):
		return nil, fmt.Errorf("%w: manifest.json holds a bad hash", ErrVerify)
	case man.BundleBytes <= 0 || man.BundleBytes > maxBundle:
		return nil, fmt.Errorf("%w: manifest.json holds a bad bundle size", ErrVerify)
	}

	return man, nil
}

func checkSums(sums []byte, man *Manifest, manifest []byte) error {
	manifestSum := sha256.Sum256(manifest)
	want := map[string]string{
		man.Name + ".tar.zst": man.BundleSHA256,
		manifestFile:          hex.EncodeToString(manifestSum[:]),
	}

	for line := range strings.SplitSeq(string(sums), "\n") {
		sum, name, found := strings.Cut(strings.TrimSpace(line), "  ")
		if found && want[name] == sum {
			delete(want, name)
		}
	}

	if len(want) != 0 {
		return fmt.Errorf("%w: SHA256SUMS does not match manifest.json", ErrVerify)
	}

	return nil
}

func (opts *Options) download(ctx context.Context, url, dir string, man *Manifest) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, bundleWait)
	defer cancel()

	resp, err := opts.open(ctx, url)
	if err != nil {
		return "", err
	}

	out, err := os.CreateTemp(dir, "bundle-*.tar.zst")
	if err != nil {
		return "", errors.Join(fmt.Errorf("%w: %w", ErrRefused, err), resp.Body.Close())
	}

	hash := sha256.New()
	size, copyErr := io.Copy(
		io.MultiWriter(out, hash),
		io.LimitReader(resp.Body, man.BundleBytes+1),
	)

	err = errors.Join(copyErr, out.Close(), resp.Body.Close())
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	if size != man.BundleBytes || hex.EncodeToString(hash.Sum(nil)) != man.BundleSHA256 {
		return "", fmt.Errorf("%w: the bundle does not match the signed manifest", ErrVerify)
	}

	return out.Name(), nil
}

func Install(ctx context.Context, opts *Options) error {
	if opts.Version != "" && !versionPattern.MatchString(opts.Version) {
		return fmt.Errorf("%w: %q: use a number such as 0.1.0", ErrUsage, opts.Version)
	}

	err := checkPlatform(opts)
	if err != nil {
		return err
	}

	manifest, err := opts.get(ctx, releaseURL(opts.Base, opts.Version, manifestFile), maxSmall)
	if err != nil {
		return err
	}

	man, err := parseManifest(manifest)
	if err != nil {
		return err
	}

	sums, err := opts.get(ctx, releaseURL(opts.Base, opts.Version, sumsFile), maxSmall)
	if err != nil {
		return err
	}

	err = checkSums(sums, man, manifest)
	if err != nil {
		return err
	}

	slot := man.RattleSHA256[:idLength]

	_, statErr := os.Stat(filepath.Join(opts.Root, "toolchains", slot))
	if statErr == nil {
		return opts.finish(slot, "already installed")
	}

	return opts.fetchAndUnpack(ctx, man, slot)
}

func (opts *Options) fetchAndUnpack(ctx context.Context, man *Manifest, slot string) (err error) {
	parent := filepath.Join(opts.Root, "toolchains")

	err = os.MkdirAll(parent, dirPerm)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	work, err := os.MkdirTemp(parent, ".work-")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()

	bundle, err := opts.download(
		ctx,
		releaseURL(opts.Base, opts.Version, man.Name+".tar.zst"),
		work,
		man,
	)
	if err != nil {
		return err
	}

	proof, err := opts.get(ctx, releaseURL(opts.Base, opts.Version, provenanceFile), maxSmall)
	if err != nil {
		return err
	}

	err = opts.Verifier.Verify(ctx, proof, man.BundleSHA256)
	if err != nil {
		return fmt.Errorf("%w: build provenance: %w", ErrVerify, err)
	}

	stage := filepath.Join(work, "unpacked")

	err = unpack(bundle, stage, man.Name)
	if err != nil {
		return err
	}

	root := filepath.Join(stage, man.Name)

	err = checkFiles(root, man)
	if err != nil {
		return err
	}

	err = os.Rename(root, filepath.Join(parent, slot))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	return opts.finish(slot, "installed")
}

func checkFiles(root string, man *Manifest) error {
	for path, want := range map[string]string{
		"bin/rattle": man.RattleSHA256,
		"bin/antt":   man.AnttSHA256,
	} {
		got, err := fileSum(filepath.Join(root, path))
		if err != nil || got != want {
			return fmt.Errorf("%w: %s does not match the signed manifest", ErrVerify, path)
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

func (opts *Options) finish(slot, what string) error {
	current := filepath.Join(opts.Root, "current")
	next := current + ".new"

	err := os.Remove(next)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	err = os.Symlink(filepath.Join("toolchains", slot), next)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	err = os.Rename(next, current)
	if err != nil {
		removeErr := os.Remove(current)
		if removeErr == nil || errors.Is(removeErr, fs.ErrNotExist) {
			err = os.Rename(next, current)
		}
	}

	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	say.Printf(
		opts.Out,
		"Toolchain %s %s in %s.\nAdd it to your PATH:\n  export PATH=\"%s:$PATH\"\n",
		slot,
		what,
		filepath.Join(opts.Root, "toolchains", slot),
		filepath.Join(opts.Root, "current", "bin"),
	)

	return nil
}
