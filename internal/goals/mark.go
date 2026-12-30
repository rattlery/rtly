package goals

import "github.com/rattlery/rtly/internal/ide"

// Find gives the line of the mark in f from 1, and whether the item is unchanged.
func (Mark) Find(_ *ide.File) (int, bool) { return 0, false }
