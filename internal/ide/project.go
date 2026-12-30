package ide

import "context"

type Target struct {
	File, Package, Version string
	Item                   Item
	Local                  bool
	Sure                   Certainty
}

type Ref struct {
	File                string
	At                  Span
	Sure                Certainty
	InContract, InProof bool
}

type Call struct {
	From, To Target
	At       Span
}

// Project is one project and the packages its lock names.
type Project struct{ dir string }

func Open(dir string) *Project { return &Project{dir: dir} }

func (*Project) Edit(_, _ string) {}

func (*Project) Close(_ string) {}

func (*Project) Changed(_ ...string) {}

// Now never waits: the last links and the current text.
func (*Project) Now() *Snapshot { return &Snapshot{} }

func (p *Project) Wait(_ context.Context) (*Snapshot, error) { return p.Now(), nil }
