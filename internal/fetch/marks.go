package fetch

import "fmt"

// Marks are what the hub holds against a version: results that differ, and a dispute.
type Marks struct {
	Disputed string
	Differs  int
}

// Lines words the marks as labels on the version.
func (m Marks) Lines() []string {
	var out []string

	if m.Differs > 0 {
		out = append(out, fmt.Sprintf(
			"failing its re-check: results that differ from its claims: %d", m.Differs))
	}

	if m.Disputed != "" {
		out = append(out, "disputed: "+m.Disputed)
	}

	return out
}

func (n *packageNote) marks(version string) Marks {
	var out Marks

	for idx := range n.Versions {
		if each := &n.Versions[idx]; each.Version == version {
			out = Marks{Disputed: each.Disputed, Differs: each.Recheck.Differs}
		}
	}

	return out
}

func (n *packageNote) doubts(version string) []string { return n.marks(version).Lines() }
