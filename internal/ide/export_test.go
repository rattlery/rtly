package ide

import "strings"

// Occurrence is one word that names something, with what it names or why it names nothing.
type Occurrence struct {
	Why   string
	Found []Target
	At    Span
}

// Reread is how many more lexemes were read to find the file's lambdas than it has.
func (s *Snapshot) Reread(name string) int {
	facts := s.facts(s.files[key(name)])

	return facts.walked - len(facts.all)
}

// Named is the name of the file as targets give it.
func (*Snapshot) Named(name string) string { return key(name) }

// Words is every word of the file that names something.
func (s *Snapshot) Words(name string) []Occurrence {
	from := s.files[key(name)]
	facts := s.facts(from)

	var out []Occurrence

	for index := range facts.sites {
		one := &facts.sites[index]
		found, why := s.answer(from, one)

		if len(found) > 0 {
			why = ""
		} else if why == "" {
			why = whyUnknown
		}

		if !strings.HasPrefix(one.name(), "'") {
			out = append(out, Occurrence{Why: why, Found: found, At: one.at})
		}
	}

	return out
}

func DetailIn(name, text string) string { return uncommentedIn(name, text) }
