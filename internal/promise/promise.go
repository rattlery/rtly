// Package promise compares what the contracts of two versions state.
package promise

import (
	"io/fs"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/ide"
)

type Impact struct {
	Function  string
	Lost, New []string
	Call      ide.Ref
}

func Own(_, _ fs.FS, _ string) ([]diff.Change, error) { return nil, nil }

func Update(_ *ide.Snapshot, _ string, _, _ fs.FS) ([]Impact, error) { return nil, nil }
