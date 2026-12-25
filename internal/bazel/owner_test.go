package bazel_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestCacheFolderOfOthersIsNotTrusted(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		want  error
		mode  uint32
		owner int
	}{
		{want: nil, mode: 0o755, owner: 1},
		{want: nil, mode: 0o775, owner: 1},
		{want: bazel.ErrOpen, mode: 0o777, owner: 1},
		{want: bazel.ErrOwner, mode: 0o755, owner: 2},
	} {
		err := bazel.FolderTrust(fs.FileMode(one.mode), one.owner, 1)
		if !errors.Is(err, one.want) {
			t.Fatal(one, err)
		}
	}
}
