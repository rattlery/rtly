// Package goals holds what a run of the compiler said about a project.
package goals

type State uint8

const (
	Checked State = iota
	Open
	Failed
	Changed
	NotRun
)

type Value struct{ Name, Text string }

type Goal struct {
	File, Function          string
	Name, Statement, Answer string
	Facts                   []string
	Example                 []Value
	Mark                    Mark
	// Line and Column count from 1.
	Line, Column int
}

// Mark is a place inside an item: the item, its bytes and the offset in it.
type Mark struct {
	Path   string
	Hash   [32]byte
	Offset int
}
