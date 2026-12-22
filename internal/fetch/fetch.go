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
	"os"
	"path/filepath"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/text/unicode/norm"
)

const (
	gzipFirst  = 0x1f
	gzipSecond = 0x8b
)

//nolint:govet // the embedded package stays first, so the field order is fixed
type Result struct {
	lock.Package

	Tier     string
	Note     string
	Imported bool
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

	cooldown, err := CooldownFor(dir, -1)
	if err != nil {
		return Result{}, err
	}

	client, err := New(hubURL)
	if err != nil {
		return Result{}, err
	}

	client.Cooldown = cooldown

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

	row, note, err := c.pickRow(ctx, dir, spec)
	if err != nil {
		return Fetched{}, err
	}

	want := &Want{
		Spec:    spec,
		Version: row.Vers,
		SHA256:  row.SHA256,
		Size:    row.Size,
		Index:   row.Index,
	}

	res, err := c.admit(ctx, dir, &row, want)
	if err != nil {
		return Fetched{}, err
	}

	data, err := c.download(ctx, row.SHA256, row.Size)
	if err != nil {
		return Fetched{}, err
	}

	res.Note = note

	return Fetched{Data: data, Result: res, Yanked: row.Yanked}, nil
}

func (c *Client) install(ctx context.Context, dir, text string) (Result, error) {
	got, err := c.Fetch(ctx, dir, text)
	if err != nil {
		return Result{}, err
	}

	spec, _ := ParseSpec(text) //nolint:errcheck // Fetch parsed it

	err = unpack(
		got.Data,
		filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, got.Version),
	)
	if err != nil {
		return Result{}, err
	}

	return got.Result, nil
}

func Extract(data []byte, into string) error {
	return unpack(data, into)
}

func (c *Client) admit(
	ctx context.Context, dir string, row *indexRow, want *Want,
) (Result, error) {
	entry, err := c.CheckLog(ctx, dir, want)
	if err != nil {
		return Result{}, err
	}

	tier := row.Tier
	if entry.Imported() {
		tier = TierImported
	}

	err = c.checkMinTier(ctx, dir, &entry, want)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Name:      want.Spec.Full(),
		Version:   row.Vers,
		SHA256:    "sha256:" + row.SHA256,
		Publisher: entry.Publisher.String(),
		Index:     row.Index,
		Direct:    false,
		Tier:      tier,
		Note:      "",
		Imported:  entry.Imported(),
	}, nil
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
			"sha256:"+hexSum+" is in neither the cache nor "+VendorPath+": run again without --offline",
		)
	}

	data, err := c.get(ctx, c.hub("/v0/archive/"+hexSum), MaxArchive)
	if errors.Is(err, ErrNetwork) {
		data, err = c.get(ctx, c.archiveURL(hexSum), MaxArchive)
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

	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != hexSum {
		return nil, fmt.Errorf("%w: the archive does not match its sha256", ErrVerify)
	}

	if c.CacheDir == "" {
		c.memo.uncached.Do(func() {
			c.warnf("no cache folder, so downloads are not kept: set HOME or %s", CacheEnv)
		})
	}

	_ = store(c.CacheDir, hexSum, data) //nolint:errcheck // the cache is optional

	return data, nil
}

func Download(ctx context.Context, c *Client, hexSum string) ([]byte, error) {
	return c.download(ctx, hexSum, 0)
}

func unpack(data []byte, into string) error {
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

	_, err = archive.Extract(
		bytes.NewReader(tarBytes),
		int64(len(tarBytes)),
		"sha256:"+hex.EncodeToString(sum[:]),
		into,
	)
	if err != nil {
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
