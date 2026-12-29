package calls

import (
	"cmp"
	"io/fs"
	"slices"
	"testing/fstest"
	"time"
)

// Use is one call of a function of a locked package. It is written in File from byte Start up to
// End, and Function is the name that the package's row in Used has.
type Use struct {
	File     string
	Package  string
	Version  string
	Function string
	Start    int
	End      int
}

// use notes where the path from pos up to after is written, without the generics that follow it.
func (c *counter) use(unit *parser, pos, after int) {
	last := pos

	for spot := pos; spot < after; spot++ {
		switch {
		case unit.at(spot) == "<":
			spot = unit.angles(spot) - 1
		case unit.isWord(spot):
			last = spot
		default:
		}
	}

	pkg := c.owners[c.counted]
	c.found.Uses = append(c.found.Uses, Use{
		File: unit.file, Package: pkg.Name, Version: pkg.Version, Function: c.rows[c.counted].Name,
		Start: unit.tokens[pos].at, End: unit.tokens[last].end,
	})
}

func sortUses(uses []Use) {
	slices.SortFunc(uses, func(left, right Use) int {
		return cmp.Or(cmp.Compare(left.File, right.File), cmp.Compare(left.Start, right.Start))
	})
}

type unsaved struct {
	saved fs.FS
	text  map[string]string
}

// Unsaved is project with the text of open documents, by slash path, in place of the files'.
func Unsaved(project fs.FS, text map[string]string) fs.FS {
	return unsaved{saved: project, text: text}
}

func (u unsaved) Open(name string) (fs.File, error) {
	text, open := u.text[name]
	if !open {
		return u.saved.Open(name) //nolint:wrapcheck // the file system's own error
	}

	one := fstest.MapFS{
		name: &fstest.MapFile{Data: []byte(text), Mode: 0, ModTime: time.Time{}, Sys: nil},
	}

	return one.Open(name) //nolint:wrapcheck // the file system's own error
}
