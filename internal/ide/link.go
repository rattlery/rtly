package ide

// Snapshot is the project as it was read at one moment.
type Snapshot struct{}

func (*Snapshot) File(_ string) *File { return nil }

func (*Snapshot) At(_ string, _ int) []Target { return nil }

func (*Snapshot) Visible(_ string, _ int) []Target { return nil }

func (*Snapshot) Members(_ string, _ int) []Target { return nil }

//nolint:gocritic // the callers hold values
func (*Snapshot) References(_ Target) []Ref { return nil }

//nolint:gocritic // the callers hold values
func (*Snapshot) Calls(_ Target) []Call { return nil }

//nolint:gocritic // the callers hold values
func (*Snapshot) Callers(_ Target) []Call { return nil }

func (*Snapshot) Symbols(_ string, _ int) []Target { return nil }
