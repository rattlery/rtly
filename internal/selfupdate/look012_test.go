package selfupdate_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/selfupdate"
)

func TestRunUpdatesAPackageManagersCopyAsIn0110(t *testing.T) {
	t.Parallel()

	rel := sign(t, "new")
	srv := serve(t, rel)

	for name, from := range map[string]string{"older": "1.1.0", "newest": "1.2.0"} {
		target := installed(t)
		dir := filepath.Dir(target)

		err := errors.Join(
			os.WriteFile(filepath.Join(dir, "install.json"), []byte("{}"), 0o600),
			os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0o600),
			selfupdate.Run(
				t.Context(),
				options(srv.URL, target, from, new(bytes.Buffer), rel.signer.Public()),
			),
		)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
