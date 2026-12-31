package ide

type Item struct {
	Name, Path, Container, Signature, Doc string
	Clauses                               []Clause
	At, Body, Whole                       Span
	// Hash is of the source bytes without comments.
	Hash                [32]byte
	Kind                Kind
	Public, Ghost, Test bool
}

type Use struct {
	Name, Path string
	// Vis is empty for a private use, "pub", or the word in the brackets of "pub(...)".
	Vis        string
	At         Span
	InContract bool
}

type Token struct {
	At                           Span
	Kind                         Kind
	Declares, Ghost, Proof, Hole bool
}

type File struct {
	Path, Text    string
	Items         []Item
	Uses          []Use
	Holes, Broken []Span
	Lang          Lang
}
