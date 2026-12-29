package calls

// Memo keeps the files that one Scan has read, so that the next reads only what changed.
type Memo struct{ last, next map[sourceKey]*source }

type sourceKey struct{ file, text string }

// read gives its own copy of a file, since a crate writes into it. A nil Memo keeps nothing.
func (m *Memo) read(file, text string) *source {
	if m == nil {
		return read(file, text)
	}

	key := sourceKey{file: file, text: text}

	got := m.next[key]
	if got == nil {
		got = m.last[key]
	}

	if got == nil {
		got = read(file, text)
	}

	m.next[key] = got
	out := *got

	return &out
}
