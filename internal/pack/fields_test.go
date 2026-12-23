package pack_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestRefusalNamesTheMissingFields(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, pack.ManifestFile), []byte(`{"name":"foo/bar"}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Pack(dir)
	if err == nil || !strings.Contains(err.Error(), "add the missing field(s): cache_key") ||
		!strings.Contains(err.Error(), "rtly init --license MIT") ||
		strings.Contains(err.Error(), "name,") {
		t.Errorf("err %v", err)
	}
}

func TestEveryFieldSaysWhatItHolds(t *testing.T) {
	t.Parallel()

	fields := pack.Fields()
	if len(fields) != 10 {
		t.Fatalf("fields %v", fields)
	}

	for _, field := range fields {
		if field.Name == "" || field.Holds == "" {
			t.Errorf("field %+v", field)
		}
	}
}
