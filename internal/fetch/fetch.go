package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/core/tier"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"
)

const (
	gzipFirst  = 0x1f
	gzipSecond = 0x8b
	ownerExec  = 0o100
)

// The log positions from which the hub judges with repository names, as fixed by its Bazel registry.
// Versions below keep the bytes and claims they were published with.
const (
	NamesFrom     = 685
	RepoRulesFrom = 1140
)

//nolint:govet // the embedded package stays first, so the field order is fixed
type Result struct {
	lock.Package

	Tier      string
	TrustTier string
	Imported  bool
}

// StatedNames and RepoRules read the log position, which the inclusion proof holds the hub to.
func StatedNames(index int64) bool { return index >= NamesFrom }

func RepoRules(index int64) bool { return index >= RepoRulesFrom }

func trustTier(entry *Entry) string {
	name, err := tier.Of(tier.Facts{Kind: loggedKind(entry), Rechecked: false, Disputed: false})
	if err != nil {
		return ""
	}

	return string(name)
}

func (r Result) String() string {
	return fmt.Sprintf(
		"%s@%s %s (claimed by the publisher)",
		r.Name,
		r.Version,
		r.Tier,
	)
}

func Add(ctx context.Context, hubURL, dir, spec string) (Result, error) {
	_, err := ParseSpec(spec)
	if err != nil {
		return Result{}, err
	}

	client, err := New(hubURL)
	if err != nil {
		return Result{}, err
	}

	all, err := client.AddTree(ctx, dir, spec, true)
	if err != nil {
		return Result{}, err
	}

	return all[0], nil
}

func (c *Client) Add(ctx context.Context, dir, text string) (Result, error) {
	res, err := c.install(ctx, dir, text)
	if err != nil {
		return Result{}, err
	}

	file, err := lock.Read(dir)
	if err != nil {
		return Result{}, fmt.Errorf("lock: %w", err)
	}

	err = lock.Write(dir, file.With(&res.Package))
	if err != nil {
		return Result{}, fmt.Errorf("lock: %w", err)
	}

	return res, nil
}

type Fetched struct {
	Result

	Data   []byte
	Yanked bool
}

func (c *Client) Fetch(ctx context.Context, dir, text string) (Fetched, error) {
	spec, err := ParseSpec(text)
	if err != nil {
		return Fetched{}, err
	}

	if c.Offline {
		c.keepInstalled(dir, spec)
	}

	row, err := c.takeRow(ctx, spec)
	if err != nil {
		return Fetched{}, err
	}

	spec = row.of(spec)
	want := &Want{
		Spec:    spec,
		Version: row.Vers,
		SHA256:  row.SHA256,
		Size:    row.Size,
		Index:   row.Index,
	}

	res, err := c.admit(ctx, dir, &row, want)
	if c.Offline && errors.Is(err, ErrNotSaved) {
		return Fetched{}, fmt.Errorf("%w. Once online, run: rtly add %s@%s",
			err, spec.Full(), row.Vers)
	}

	if err != nil {
		return Fetched{}, err
	}

	if c.Have != nil && c.Have("sha256:"+row.SHA256) {
		return Fetched{Data: nil, Result: res, Yanked: row.Yanked}, nil
	}

	data, err := c.download(ctx, row.SHA256, row.Size)
	if err != nil {
		return Fetched{}, err
	}

	return Fetched{Data: data, Result: res, Yanked: row.Yanked}, nil
}

// ManifestHash is the hash of the rattlery.json that whoever adds spec installs.
func (c *Client) ManifestHash(ctx context.Context, dir string, spec Spec) (string, error) {
	got, err := c.Fetch(ctx, dir, spec.Full()+"@"+spec.Version)
	if err != nil {
		return "", err
	}

	return manifestHash(got.Data)
}

// UnsignedManifestHash is ManifestHash for a version the witness has not signed yet.
func (c *Client) UnsignedManifestHash(ctx context.Context, spec Spec) (string, error) {
	row, err := c.takeRow(ctx, spec)
	if err != nil {
		return "", err
	}

	data, err := c.download(ctx, row.SHA256, row.Size)
	if err != nil {
		return "", err
	}

	return manifestHash(data)
}

func manifestHash(data []byte) (string, error) {
	into, err := os.MkdirTemp("", "rtly-sibling-")
	if err != nil {
		return "", fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(into) //nolint:errcheck // a leftover temp folder is harmless

	// unpack leaves a folder that is already there as it is.
	into = filepath.Join(into, "pkg")

	err = Unpack(data, into)
	if err != nil {
		return "", err
	}

	raw, err := pack.ReadManifest(into)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by pack
	}

	return manifest.Hash(raw), nil
}

func (c *Client) install(ctx context.Context, dir, text string) (Result, error) {
	got, err := c.Fetch(ctx, dir, text)
	if err != nil {
		return Result{}, err
	}

	err = c.SameForBazel(c.onceAfterTheCopy(ctx), dir, &got.Package)
	if err != nil {
		return Result{}, err
	}

	spec, _ := ParseSpec(text) //nolint:errcheck // Fetch parsed it

	if c.Offline {
		c.sayCached(got.Name, got.Version)
	}

	err = c.RefuseDisputed(ctx, dir, got.Name, got.Version)
	if err != nil {
		return Result{}, err
	}

	into, err := c.trusted(dir, spec, got.Version, got.Data)
	if err != nil {
		return Result{}, err
	}

	err = Unpack(got.Data, into)
	if err != nil {
		return Result{}, err
	}

	IgnoreInstalled(dir)

	return got.Result, nil
}

// trusted gives the folder to unpack into, emptied when what lies there is not the logged archive.
func (c *Client) trusted(dir string, spec Spec, version string, data []byte) (string, error) {
	into := filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, version)

	err := pkgdir.Unlink(dir, spec.Owner, spec.Name, version)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by pkgdir
	}

	_, err = os.Stat(into)
	if err != nil || Installed(into, data) {
		return into, nil //nolint:nilerr // nothing there yet
	}

	err = pkgdir.Remove(dir, spec.Owner, spec.Name, version)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by pkgdir
	}

	c.notef(
		"Replacing %s: its installed files differed from the logged archive.",
		filepath.ToSlash(into),
	)

	return into, nil
}

const manifestName = "rattlery.json"

// Installed is SameSource with the manifest, which the source hash does not cover, unchanged too.
func Installed(folder string, data []byte) bool {
	tarBytes, err := plain(data, MaxArchive)
	if err != nil || !SameSource(folder, data) {
		return false
	}

	want, err := manifestIn(tarBytes)
	if err != nil {
		return false
	}

	have, err := swap.Read(filepath.Join(folder, manifestName))
	if want == nil {
		return errors.Is(err, os.ErrNotExist)
	}

	return err == nil && bytes.Equal(have, want)
}

func manifestIn(tarBytes []byte) ([]byte, error) {
	reader := tar.NewReader(bytes.NewReader(tarBytes))

	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}

		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}

		if hdr.Name == manifestName {
			data, readErr := io.ReadAll(reader)
			if readErr != nil {
				return nil, fmt.Errorf("read archive: %w", readErr)
			}

			return data, nil
		}
	}
}

// Repacked writes the archive of an installed folder again, or nil when it is not the one of hexSum.
// Executable bits come from the folder or, where it keeps none, from unpacking's note or "#!" lines.
func Repacked(folder, hexSum string) []byte {
	tree, err := packed(folder)
	if err != nil {
		return nil
	}

	if sumHex(tree) == hexSum {
		return tree
	}

	for _, names := range []map[string]bool{noted(folder, hexSum), scripts(folder)} {
		tree, err = packedAs(folder, names)
		if err == nil && sumHex(tree) == hexSum {
			return tree
		}
	}

	return nil
}

// scripts guesses the executables of a package installed before unpacking noted them.
func scripts(folder string) map[string]bool {
	out := map[string]bool{}
	root := os.DirFS(folder)

	visit := func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		data, err := fs.ReadFile(root, name)
		out[name] = bytes.HasPrefix(data, []byte("#!"))

		return err //nolint:wrapcheck // dropped below
	}

	_ = fs.WalkDir(root, ".", visit) //nolint:errcheck // a guess that the sha256 then checks

	return out
}

// execNote is where the executable files of an archive unpacked in a project are listed, or "".
func execNote(folder, hexSum string) string {
	at := strings.LastIndex(folder, filepath.Join(".rtly", "pkgs")+string(filepath.Separator))
	if at < 0 {
		return ""
	}

	return filepath.Join(folder[:at], ".rtly", "exec", hexSum)
}

func noted(folder, hexSum string) map[string]bool {
	out := map[string]bool{}

	data, err := os.ReadFile(execNote(folder, hexSum))
	if err != nil {
		return out
	}

	for name := range strings.SplitSeq(string(data), "\n") {
		out[name] = true
	}

	return out
}

func noteExec(tarBytes []byte, into string) {
	path := execNote(into, sumHex(tarBytes))
	reader := tar.NewReader(bytes.NewReader(tarBytes))

	var names []string

	for {
		hdr, err := reader.Next()
		if err != nil {
			break
		}

		if hdr.Typeflag == tar.TypeReg && hdr.Mode&ownerExec != 0 {
			names = append(names, hdr.Name)
		}
	}

	if path == "" || len(names) == 0 || os.MkdirAll(filepath.Dir(path), dirPerm) != nil {
		return
	}

	// Without the note, verify reports the package as changed where no executable bit is kept.
	list := []byte(strings.Join(names, "\n"))
	_ = os.WriteFile(path, list, filePerm) //nolint:errcheck // see above
}

// packedAs is packed with exactly the named files executable.
func packedAs(folder string, executable map[string]bool) ([]byte, error) {
	files := fstest.MapFS{}
	ahead := readFolder(folder)

	err := fs.WalkDir(ahead, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}

		if entry.IsDir() {
			files[name] = &fstest.MapFile{
				Mode:    fs.ModeDir,
				Data:    nil,
				ModTime: time.Time{},
				Sys:     nil,
			}

			return nil
		}

		data, err := fs.ReadFile(ahead, name)
		if err != nil {
			return err //nolint:wrapcheck // wrapped below
		}

		files[name] = &fstest.MapFile{Data: data, Mode: filePerm, ModTime: time.Time{}, Sys: nil}
		if executable[name] {
			files[name].Mode |= ownerExec
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("pack %s: %w", folder, err)
	}

	var tree bytes.Buffer

	err = archive.Write(&tree, files)
	if err != nil {
		return nil, fmt.Errorf("pack %s: %w", folder, err)
	}

	return tree.Bytes(), nil
}

func packed(folder string) ([]byte, error) {
	var tree bytes.Buffer

	// A folder another run has just put there can be held for a moment on Windows.
	err := swap.Retry(func() error {
		tree.Reset()

		files := readFolder(folder)
		tree.Grow(files.size)

		return archive.Write(&tree, files)
	})
	if err != nil {
		return nil, fmt.Errorf("pack %s: %w", folder, err)
	}

	return tree.Bytes(), nil
}

// SameSource reports whether the folder holds the source of the archive.
func SameSource(folder string, data []byte) bool {
	var (
		want    archive.Source
		wantErr error
		group   errgroup.Group
	)

	group.Go(func() error {
		want, wantErr = archive.SourceHash(data)

		return nil
	})

	tree, err := packed(folder)

	_ = group.Wait() //nolint:errcheck // nothing returns an error

	if err != nil || wantErr != nil {
		return false
	}

	have, err := archive.SourceHash(tree)

	return err == nil && have == want
}

// IgnoreInstalled keeps the packages out of git. A .gitignore already there stays as it is.
func IgnoreInstalled(dir string) {
	path := filepath.Join(dir, ".rtly", ".gitignore")

	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL

	file, err := os.OpenFile(path, flags, filePerm) //nolint:gosec // a fixed name under .rtly
	if err != nil {
		return
	}

	// An install never fails over git's ignore file.
	_, _ = file.WriteString("*\n") //nolint:errcheck // see above
	_ = file.Close()               //nolint:errcheck // see above
}

func Extract(data []byte, into string) error {
	return Unpack(data, into)
}

func (c *Client) admit(
	ctx context.Context, dir string, row *indexRow, want *Want,
) (Result, error) {
	entry, err := c.CheckLog(ctx, dir, want)
	if err != nil {
		return Result{}, err
	}

	claimed := row.Tier
	if entry.Imported() {
		claimed = TierImported
	}

	err = c.checkMinTier(ctx, dir, &entry, want)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Name:      want.Spec.Full(),
		Signed:    row.Signed,
		Module:    row.Module,
		Version:   row.Vers,
		SHA256:    "sha256:" + row.SHA256,
		Publisher: entry.Publisher.String(),
		Index:     row.Index,
		Direct:    false,
		Tier:      claimed,
		Imported:  entry.Imported(),
		TrustTier: trustTier(&entry),
	}, nil
}

// sayCached says it once for each version, though one run can install it twice.
func (c *Client) sayCached(name, version string) {
	line := "Offline: " + name + "@" + version + " comes from the local cache."

	if _, said := c.memo.leftOut.LoadOrStore(line, true); !said {
		c.notef("%s", line)
	}
}

func (c *Client) download(ctx context.Context, hexSum string, size int64) ([]byte, error) {
	if size > MaxArchive {
		return nil, Fail(ErrVerify, fmt.Sprintf(
			"the logged archive is %d bytes, more than the %d rtly accepts", size, MaxArchive,
		))
	}

	cached := c.local(hexSum)
	if cached != nil {
		return cached, nil
	}

	if c.Offline {
		return nil, Fail(
			ErrNetwork,
			"sha256:"+hexSum+" is in neither the cache nor "+VendorPath+": run again online",
		)
	}

	if c.Downloading != nil {
		err := c.Downloading(size)
		if err != nil {
			return nil, err
		}
	}

	data, err := c.archive(ctx, hexSum, size)
	if err != nil {
		return nil, err
	}

	if c.CacheDir == "" {
		c.memo.uncached.Do(func() {
			c.warnf("no cache folder, so downloads are not kept: set HOME or %s", CacheEnv)
		})
	}

	_ = store(c.CacheDir, hexSum, data) //nolint:errcheck // the cache is optional

	return data, nil
}

func (c *Client) archive(ctx context.Context, hexSum string, size int64) ([]byte, error) {
	ctx = context.WithValue(ctx, waitsSince{}, hub.Now())

	data, err := c.hubArchive(ctx, hexSum, size)
	// A busy hub may hold a block on the archive, which the mirror does not know.
	heard := c.MirrorURL != "" && errors.As(err, new(busy))
	if errors.Is(err, ErrNetwork) && !heard {
		redirect := err

		data, err = c.getFiles(ctx, "/a/"+hexSum, MaxArchive)
		// The hub sent the request on, so it has the archive whatever the files host says.
		if errors.As(redirect, new(away)) && errors.As(err, new(absent)) {
			err = redirect
		}
	}

	if errors.As(err, new(absent)) {
		return nil, Fail(
			ErrVerify,
			"the hub has no archive with sha256:"+hexSum+": the lock row is wrong or was edited",
		)
	}

	if err != nil {
		return nil, err
	}

	if sumHex(data) != hexSum {
		return nil, fmt.Errorf("%w: the archive does not match its sha256", ErrVerify)
	}

	return data, nil
}

var errFilesAway = Fail(ErrNetwork, "the files host does not serve")

// hubArchive asks the hub, packed first.
func (c *Client) hubArchive(ctx context.Context, hexSum string, size int64) ([]byte, error) {
	if c.MirrorURL != "" {
		ctx = context.WithValue(ctx, hasMirror{}, true)
	}

	path := "/v0/archive/" + hexSum
	packed := url.Values{"encoding": {"zstd"}}.Encode()

	data, err := c.getHub(takePacked(ctx, size), path+"?"+packed, MaxArchive)
	// A host that is away fails the plain copy too, unless it only lacks the packed one.
	dead := errors.As(err, new(away)) && !errors.As(err, new(gone))
	if dead || errors.As(err, new(busy)) || (err == nil && sumHex(data) == hexSum) {
		return data, err
	}

	return c.getHub(ctx, path, MaxArchive)
}

func Download(ctx context.Context, c *Client, hexSum string) ([]byte, error) {
	return c.download(ctx, hexSum, 0)
}

// Unpack lays an archive out in the folder into, which must not be there yet.
func Unpack(data []byte, into string) error {
	_, err := os.Stat(into)
	if err == nil {
		return nil
	}

	tarBytes, err := plain(data, MaxArchive)
	if err != nil {
		return err
	}

	err = checkNames(tarBytes)
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(into), dirPerm)
	if err != nil {
		return fmt.Errorf("make package folder: %w", err)
	}

	sum := sha256.Sum256(tarBytes)

	noteExec(tarBytes, into)

	_, err = archive.Extract(
		bytes.NewReader(tarBytes),
		int64(len(tarBytes)),
		"sha256:"+hex.EncodeToString(sum[:]),
		into,
	)
	if err != nil && !Installed(into, data) {
		return fmt.Errorf("%w: unpack: %w", ErrVerify, err)
	}

	return nil
}

func checkNames(tarBytes []byte) error {
	reader := tar.NewReader(bytes.NewReader(tarBytes))

	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("%w: tar: %w", ErrVerify, err)
		}

		if !norm.NFC.IsNormalString(hdr.Name) {
			return fmt.Errorf("%w: %q is not in NFC form", ErrVerify, hdr.Name)
		}
	}
}

func plain(data []byte, limit int64) ([]byte, error) {
	if len(data) < 2 || data[0] != gzipFirst || data[1] != gzipSecond {
		return data, nil
	}

	unzip, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: gzip: %w", ErrVerify, err)
	}

	out, readErr := io.ReadAll(io.LimitReader(unzip, limit+1))
	closeErr := unzip.Close()

	err = errors.Join(readErr, closeErr)
	if err != nil {
		return nil, fmt.Errorf("%w: gzip: %w", ErrVerify, err)
	}

	if int64(len(out)) > limit {
		return nil, fmt.Errorf("%w: the archive unpacks past %d bytes", ErrVerify, limit)
	}

	return out, nil
}
