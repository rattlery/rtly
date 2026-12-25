package bazel

const ErrNoLinkRight = errNoLinkRight

func RefusedLink(name string, err error) error { return linkFailed(name, err) }

func RenameModule(text, module string) string { return renamed(text, module) }

var (
	Distrust = distrust
	ErrOwner = errOwner
	ErrOpen  = errOpen
)
