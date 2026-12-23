package main

import (
	"slices"
	"testing"
	"testing/fstest"
)

func TestPackageFoldersAtAnyDepth(t *testing.T) {
	t.Parallel()

	empty := new(fstest.MapFile)
	tree := fstest.MapFS{
		"acme/widgets/1.0.0/a":                    empty,
		"github.com/acme/widgets/1.0.0/src/a":     empty,
		"github.com/acme/widgets/1.1.0/a":         empty,
		"gitlab.com/group/sub/widgets/2.0.0/a":    empty,
		"github.com/acme/notaversion/readme/file": empty,
	}

	want := []string{"acme/widgets", widgets, "gitlab.com/group/sub/widgets"}
	if got := packageFolders(tree); !slices.Equal(got, want) {
		t.Errorf("packageFolders gives %v, want %v", got, want)
	}
}
