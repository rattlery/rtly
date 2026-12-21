package toolchain

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const (
	maxUnpacked = 8 << 30
	maxEntries  = 100000
	filePerm    = 0o644
	execPerm    = 0o755
	dirPerm     = 0o750
)

var errUnsafe = errors.New("the bundle holds an unsafe entry")

func unpack(bundle, dest, top string) error {
	src, err := os.Open(bundle) //nolint:gosec // the file rtly just downloaded
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}

	dec, err := zstd.NewReader(src, zstd.WithDecoderMaxMemory(maxUnpacked))
	if err != nil {
		return errors.Join(fmt.Errorf("%w: %w", ErrVerify, err), src.Close())
	}

	err = extract(tar.NewReader(dec), dest, top)
	dec.Close()

	if err != nil {
		err = fmt.Errorf("%w: %w", ErrVerify, err)
	}

	return errors.Join(err, src.Close())
}

func extract(reader *tar.Reader, dest, top string) error {
	var total int64

	for count := 0; ; count++ {
		head, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("read bundle: %w", err)
		}

		if count >= maxEntries {
			return fmt.Errorf("%w: too many entries", errUnsafe)
		}

		err = place(reader, head, dest, top, &total)
		if err != nil {
			return err
		}
	}
}

func place(reader io.Reader, head *tar.Header, dest, top string, total *int64) error {
	clean := path.Clean(head.Name)
	if clean != top && !strings.HasPrefix(clean, top+"/") || !filepath.IsLocal(clean) {
		return fmt.Errorf("%w: %s", errUnsafe, head.Name)
	}

	target := filepath.Join(dest, filepath.FromSlash(clean))

	switch head.Typeflag {
	case tar.TypeDir:
		err := os.MkdirAll(target, dirPerm)
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}

		return nil
	case tar.TypeReg:
		return placeFile(reader, head, target, total)
	case tar.TypeSymlink:
		return placeLink(head, clean, target, top)
	default:
		return fmt.Errorf("%w: %s is not a plain file, folder or link", errUnsafe, head.Name)
	}
}

func placeFile(reader io.Reader, head *tar.Header, target string, total *int64) error {
	*total += head.Size
	if *total > maxUnpacked {
		return fmt.Errorf("%w: unpacks past %d bytes", errUnsafe, maxUnpacked)
	}

	perm := os.FileMode(filePerm)
	if head.Mode&0o111 != 0 {
		perm = execPerm
	}

	return writeFile(reader, target, perm)
}

func placeLink(head *tar.Header, clean, target, top string) error {
	resolved := path.Join( //nolint:gosec // checked against the top folder below
		path.Dir(clean),
		head.Linkname,
	)
	if path.IsAbs(head.Linkname) || resolved != top && !strings.HasPrefix(resolved, top+"/") {
		return fmt.Errorf("%w: %s links outside the bundle", errUnsafe, head.Name)
	}

	err := os.MkdirAll(filepath.Dir(target), dirPerm)
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}

	err = os.Symlink(filepath.FromSlash(head.Linkname), target)
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}

	return nil
}

func writeFile(src io.Reader, target string, perm os.FileMode) error {
	err := os.MkdirAll(filepath.Dir(target), dirPerm)
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}

	out, err := os.OpenFile( //nolint:gosec // inside the work folder, checked by place
		target,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		perm,
	)
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}

	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()

	return errors.Join(copyErr, closeErr)
}
