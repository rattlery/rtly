package fetch_test

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func FuzzUnpack(f *testing.F) {
	for _, name := range []string{"lib/a.rattle", "../escape", "/abs", "a/../../b"} {
		var buf bytes.Buffer

		out := tar.NewWriter(&buf)
		//nolint:exhaustruct_v5 // a plain file
		header := tar.Header{Name: name, Mode: 0o644, Size: 1}

		err := out.WriteHeader(&header)
		if err != nil {
			f.Fatal(err)
		}

		_, err = out.Write([]byte("x"))
		if err != nil {
			f.Fatal(err)
		}

		err = out.Close()
		if err != nil {
			f.Fatal(err)
		}

		f.Add(buf.Bytes())
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		root := t.TempDir()
		//nolint:errcheck // any input may be refused
		_ = fetch.Unpack(data, filepath.Join(root, "in", "pkg"))

		for folder, allowed := range map[string]string{root: "in", filepath.Join(root, "in"): "pkg"} {
			entries, err := os.ReadDir(folder)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}

			for _, entry := range entries {
				if entry.Name() != allowed {
					t.Fatalf("unpack wrote %s beside the package", entry.Name())
				}
			}
		}
	})
}
