package bazel

import "io/fs"

const ErrNoLinkRight = errNoLinkRight

func RefusedLink(name string, err error) error { return linkFailed(name, err) }

func RenameModule(text, module string) string { return renamed(text, module) }

var (
	ErrOwner = errOwner
	ErrOpen  = errOpen
)

func FolderTrust(mode fs.FileMode, owner, self int) error { return distrust(mode, owner, self) }
