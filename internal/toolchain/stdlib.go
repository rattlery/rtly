package toolchain

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	stdWindow = 128 << 20
	stdPart   = ".part"
	stdMarker = "rtly-std.sha256"
	// StdLock is the lock file in the folder that holds every standard library.
	StdLock     = ".lock"
	stdStale    = 24 * time.Hour
	stdDirPerm  = 0o755
	filePermStd = 0o644
	stdGB       = 1e9
)

var stdName = regexp.MustCompile(`^(ac|cas)/([0-9a-f]{2})/([0-9a-f]{64})$`)

// StdLib is the proved standard library a toolchain package names.
type StdLib struct {
	SHA256       string `json:"sha256"`
	Compiler     string `json:"-"`
	Size         int64  `json:"size"`
	UnpackedSize int64  `json:"unpackedSize"`
}

func (i *Info) standard() *StdLib {
	lib := i.Std
	if lib == nil || !hashPattern.MatchString(lib.SHA256) || lib.Size <= 0 ||
		lib.UnpackedSize <= 0 {
		return nil
	}

	got := *lib
	got.Compiler = i.RattleSHA256

	return &got
}

// FindStd checks the installed toolchain package against the hub, as a fetch does, and gives
// the standard library it names, or nil. It downloads and installs no toolchain.
func FindStd(ctx context.Context, opts *Options) (string, *StdLib, error) {
	if agent.LocalCompiler() {
		return "", nil, errOwnOnly
	}

	err := CheckPlatform(opts.GOOS, opts.GOARCH, opts.Cpuinfo)
	if err != nil {
		return "", nil, err
	}

	version := opts.Pin
	if version == "" {
		version = readMarker(linkedSlot(opts.Root)).Version
	}

	missing := fmt.Errorf("%w: the toolchain is not installed: run rtly toolchain install",
		ErrUsage)
	if version == "" {
		return "", nil, missing
	}

	opts.Hub.AnyTier = true
	opts.Hub.Have = func(string) bool { return true }

	got, err := opts.Hub.Fetch(ctx, opts.Dir, Package+"@"+version)
	if err != nil {
		return "", nil, hubError(err)
	}

	slot := intact(opts.Root, got.SHA256)
	if slot == "" {
		return "", nil, missing
	}

	info, err := readInfo(slot)
	if err != nil {
		return "", nil, err
	}

	return got.Version, info.standard(), nil
}

// LocalStd is the standard library named by an installed toolchain, the linked one when
// version is empty. It asks no network, so it is only good for an offer.
func LocalStd(root, version string) (string, *StdLib) {
	if agent.LocalCompiler() {
		return "", nil
	}

	found := slots(root)
	if version == "" {
		found = []string{linkedSlot(root)}
	}

	index := slices.IndexFunc(found, func(slot string) bool {
		marker := readMarker(slot)

		return marker.Version != "" && (version == "" || marker.Version == version)
	})
	if index < 0 {
		return "", nil
	}

	info, err := readInfo(found[index])
	if err != nil {
		return "", nil
	}

	return readMarker(found[index]).Version, info.standard()
}

// StdFetch is one download of a standard library into the folder Dest.
type StdFetch struct {
	Hub  *fetch.Client
	Lib  *StdLib
	Free func(string) (uint64, bool)
	Out  io.Writer
	// Log takes plain lines where Out is no terminal.
	Log  io.Writer
	Dest string
}

// MarkedStd is the hash of the library that was put whole into dir, or "".
func MarkedStd(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, stdMarker)) //nolint:gosec // our own cache folder
	if err != nil || !hashPattern.Match(data) {
		return ""
	}

	return string(data)
}

// Run puts the library in Dest in one rename and then marks it. A cut download is kept beside
// it and resumed by the next run.
func (s *StdFetch) Run(ctx context.Context) error {
	parent := filepath.Dir(s.Dest)

	err := os.MkdirAll(parent, stdDirPerm)
	if err != nil {
		return stdUnwritable(parent, err)
	}

	release, err := projlock.Take(ctx, filepath.Join(parent, StdLock), "rtly toolchain",
		func(holder string) {
			if s.Out != nil {
				say.Printf(s.Out, "waiting for %s to finish its download\n", holder)
			}
		})
	if err != nil {
		return err //nolint:wrapcheck // worded by projlock
	}

	defer release()

	if MarkedStd(s.Dest) == s.Lib.SHA256 {
		return nil
	}

	return s.fetch(ctx)
}

func (s *StdFetch) fetch(ctx context.Context) error {
	parent := filepath.Dir(s.Dest)
	sum := strings.TrimPrefix(s.Lib.SHA256, "sha256:")
	part := filepath.Join(parent, sum+stdPart)

	sweepStd(parent, part)

	have, err := s.kept(part)
	if err != nil {
		return err
	}

	err = s.room(parent, have)
	if err != nil {
		return err
	}

	if have < s.Lib.Size {
		err = s.downloadRest(ctx, part, sum, have)
		if err != nil {
			return err
		}
	}

	err = checkPart(part, sum, s.Lib.Size)
	if errors.Is(err, ErrVerify) {
		_ = os.Remove(part) //nolint:errcheck // the next run finds it wrong again
	}

	if err != nil {
		return err
	}

	return s.place(ctx, part)
}

// kept is how much of an earlier download is there to resume.
func (s *StdFetch) kept(part string) (int64, error) {
	info, err := os.Lstat(part)
	if err != nil {
		return 0, nil //nolint:nilerr // none
	}

	if info.Mode().IsRegular() && info.Size() <= s.Lib.Size {
		return info.Size(), nil
	}

	err = os.Remove(part)
	if err != nil {
		return 0, stdUnwritable(part, err)
	}

	return 0, nil
}

func (s *StdFetch) room(parent string, have int64) error {
	need := s.Lib.Size - have + s.Lib.UnpackedSize

	left, known := s.Free(parent)
	if known && left < uint64(need) { //nolint:gosec // both sizes are positive
		return fmt.Errorf("%w: the standard library needs %.1f GB free in %s, and %.1f GB are",
			ErrRefused, float64(need)/stdGB, parent, float64(left)/stdGB)
	}

	return nil
}

func (s *StdFetch) place(ctx context.Context, part string) error {
	parent := filepath.Dir(s.Dest)

	work, err := os.MkdirTemp(parent, workPrefix)
	if err != nil {
		return stdUnwritable(parent, err)
	}

	defer func() { _ = os.RemoveAll(work) }() //nolint:errcheck // gone once renamed

	got, err := unpackStd(ctx, part, work, s.Lib.UnpackedSize)
	if err == nil {
		err = got.check(s.Lib.Compiler)
	}

	// The part has the pinned hash, so bad content is the library's own and is not kept.
	if errors.Is(err, errStd) {
		_ = os.Remove(part) //nolint:errcheck // unpacked and refused again otherwise
	}

	if err != nil {
		return err
	}

	err = s.publish(work)
	if err != nil {
		return err
	}

	_ = os.Remove(part) //nolint:errcheck // swept by the next run

	return nil
}

// publish moves work to Dest. An unmarked folder there is one Bazel filled or a trim cut.
func (s *StdFetch) publish(work string) error {
	err := os.RemoveAll(s.Dest)
	if err == nil {
		//nolint:gosec // a cache of proofs, as readable as Bazel makes its own
		err = os.Chmod(work, stdDirPerm)
	}

	if err == nil {
		err = os.Rename(work, s.Dest)
	}

	if err == nil {
		err = os.WriteFile(filepath.Join(s.Dest, stdMarker), []byte(s.Lib.SHA256),
			filePermStd)
	}

	if err != nil {
		return stdUnwritable(s.Dest, err)
	}

	return nil
}

func stdUnwritable(dir string, err error) error {
	return fetch.Fail(ErrRefused, fmt.Sprintf( //nolint:wrapcheck // worded by fetch
		"could not write the standard library to %s: %v. Free the space or fix the permission, "+
			"then run: rtly toolchain std", dir, err,
	))
}

// sweepStd removes the parts of other libraries and what a killed run left unpacked.
func sweepStd(parent, keep string) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}

	for _, entry := range entries {
		path := filepath.Join(parent, entry.Name())
		info, infoErr := entry.Info()

		switch {
		case strings.HasSuffix(path, stdPart) && path != keep:
			_ = os.Remove(path) //nolint:errcheck // only tidying
		case strings.HasPrefix(entry.Name(), workPrefix) && infoErr == nil &&
			time.Since(info.ModTime()) > stdStale:
			_ = os.RemoveAll(path) //nolint:errcheck // only tidying
		default:
		}
	}
}

// errStdCut is a download that broke off and can go on from the other host.
var errStdCut = errors.New("the download broke off")

func (s *StdFetch) downloadRest(ctx context.Context, part, sum string, have int64) error {
	err := s.download(ctx, part, sum, have)
	if errors.Is(err, errStdCut) {
		have, err = s.kept(part)
		if err == nil && have < s.Lib.Size {
			err = s.download(ctx, part, sum, have)
		}
	}

	if err == nil && s.Log != nil {
		say.Printf(s.Log, "Downloaded the standard library, now unpacking it.\n")
	}

	return err
}

func (s *StdFetch) download(ctx context.Context, part, sum string, have int64) error {
	resp, err := s.Hub.Std(ctx, sum, have)
	if err != nil {
		return hubError(err)
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // only read

	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	// A host that ignores the range sends the whole file again.
	if resp.StatusCode != http.StatusPartialContent {
		flags, have = os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0
	}

	file, err := os.OpenFile(part, flags, filePermStd) //nolint:gosec // our own cache folder
	if err != nil {
		return stdUnwritable(part, err)
	}

	kept := &diskWriter{file: file, err: nil}

	shown := progress.Wrap(resp.Body, s.Out, "Downloading", s.Lib.Size-have)
	shown = progress.Lines(shown, s.Log, "Downloading the standard library", have, s.Lib.Size)

	count, err := io.Copy(kept, io.LimitReader(shown, s.Lib.Size-have+1))

	err = errors.Join(err, file.Close())

	if count > s.Lib.Size-have {
		_ = os.Remove(part) //nolint:errcheck // the next run finds it too long

		return badStd("is larger than the toolchain says")
	}

	if kept.err != nil {
		return stdUnwritable(part, kept.err)
	}

	if err != nil {
		stopped := fmt.Errorf(
			"%w: the download stopped, run rtly toolchain std again to resume: %w",
			ErrNetwork,
			err,
		)
		if ctx.Err() == nil && s.Hub.StdCut(resp.Request.URL.String()) {
			return errors.Join(errStdCut, stopped)
		}

		return stopped
	}

	return nil
}

// diskWriter keeps a failed write apart from a failed download.
type diskWriter struct {
	file io.Writer
	err  error
}

func (w *diskWriter) Write(data []byte) (int, error) {
	count, err := w.file.Write(data)
	w.err = err

	return count, err //nolint:wrapcheck // handed on as it is
}

func checkPart(part, sum string, size int64) error {
	file, err := os.Open(part) //nolint:gosec // our own cache folder
	if err != nil {
		return stdUnwritable(part, err)
	}

	defer func() { _ = file.Close() }() //nolint:errcheck // only read

	hash := sha256.New()

	count, err := io.Copy(hash, file)
	if err != nil {
		return stdUnwritable(part, err)
	}

	if count != size || hex.EncodeToString(hash.Sum(nil)) != sum {
		return badStd("does not match the hash in the toolchain")
	}

	return nil
}

var errStd = fmt.Errorf("%w: the standard library", ErrVerify)

func badStd(what string) error { return fmt.Errorf("%w %s", errStd, what) }

// unpackStd takes regular cache files only, in order, and never more bytes than total.
func unpackStd(ctx context.Context, part, into string, total int64) (*stdContents, error) {
	file, err := os.Open(part) //nolint:gosec // our own cache folder
	if err != nil {
		return nil, stdUnwritable(part, err)
	}

	defer func() { _ = file.Close() }() //nolint:errcheck // only read

	packed, err := zstd.NewReader(file,
		zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(stdWindow))
	if err != nil {
		return nil, badStd("cannot be read: " + err.Error())
	}
	defer packed.Close()

	got := &stdContents{dir: into, files: map[string]int64{}, named: map[string]bool{}}

	err = unpackFiles(ctx, tar.NewReader(packed), got, total)
	if err != nil {
		return nil, err
	}

	// The tar reader stops at the end marker, and nothing may follow it.
	after, err := io.Copy(io.Discard, io.LimitReader(packed, 1))
	if err != nil || after > 0 {
		return nil, badStd("holds more than its files")
	}

	return got, nil
}

func unpackFiles(ctx context.Context, files *tar.Reader, got *stdContents, total int64) error {
	var (
		done int64
		last string
	)

	for {
		if ctx.Err() != nil {
			return fmt.Errorf("unpack: %w", ctx.Err())
		}

		head, err := files.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return badStd("cannot be read: " + err.Error())
		}

		want, err := stdEntry(head, last, total-done)
		if err != nil {
			return err
		}

		last, done = head.Name, done+head.Size
		got.files[head.Name] = head.Size

		err = unpackOne(files, filepath.Join(got.dir, filepath.FromSlash(head.Name)),
			head.Size, want)
		if err != nil {
			return err
		}
	}

	if done != total {
		return badStd("unpacks to less than the toolchain says")
	}

	return nil
}

// plain tells whether a header is a bare file: nothing set beyond name and size.
func plain(head *tar.Header) bool {
	return head.Typeflag == tar.TypeReg && head.Format == tar.FormatUSTAR &&
		head.Mode == filePermStd && head.Uid == 0 && head.Gid == 0 &&
		head.Uname == "" && head.Gname == "" && head.ModTime.Unix() == 0
}

// stdEntry checks a header and gives the hash its content must have, or "" for an ac file.
func stdEntry(head *tar.Header, last string, left int64) (string, error) {
	match := stdName.FindStringSubmatch(head.Name)
	if !plain(head) || match == nil || !strings.HasPrefix(match[3], match[2]) || head.Name <= last {
		return "", badStd("holds " + strconv.Quote(head.Name) + ", which is not a cache file")
	}

	if head.Size < 0 || head.Size > left {
		return "", badStd("unpacks to more than the toolchain says")
	}

	if match[1] == "cas" {
		return match[3], nil
	}

	return "", nil
}

func unpackOne(src io.Reader, path string, size int64, want string) error {
	err := os.MkdirAll(filepath.Dir(path), stdDirPerm)
	if err != nil {
		return stdUnwritable(path, err)
	}

	flags := os.O_CREATE | os.O_EXCL | os.O_WRONLY

	file, err := os.OpenFile(path, flags, filePermStd) //nolint:gosec // a checked name
	if err != nil {
		return stdUnwritable(path, err)
	}

	hash := sha256.New()
	kept := &diskWriter{file: file, err: nil}
	_, err = io.CopyN(io.MultiWriter(kept, hash), src, size)

	closed := file.Close()

	failed := errors.Join(kept.err, closed)
	if failed != nil {
		return stdUnwritable(path, failed)
	}

	if err != nil {
		return badStd("cannot be read: " + err.Error())
	}

	if want != "" && hex.EncodeToString(hash.Sum(nil)) != want {
		return badStd("holds a file that does not match its name")
	}

	return nil
}
