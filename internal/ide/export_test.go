package ide

import "strings"

// Word is one word that names something, with what it names or why it names nothing.
type Word struct {
	Why   string
	Found []Target
	At    Span
}

// Named is the name of the file as targets give it.
func (*Snapshot) Named(name string) string { return key(name) }

// Words is every word of the file that names something.
func (s *Snapshot) Words(name string) []Word {
	from := s.files[key(name)]
	facts := s.facts(from)

	var out []Word

	for index := range facts.sites {
		one := &facts.sites[index]
		found, why := s.answer(from, one)

		if len(found) > 0 {
			why = ""
		} else if why == "" {
			why = whyUnknown
		}

		if !strings.HasPrefix(one.name(), "'") {
			out = append(out, Word{Why: why, Found: found, At: one.at})
		}
	}

	return out
}
