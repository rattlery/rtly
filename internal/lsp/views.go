package lsp

import "encoding/json"

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type ViewAsk struct {
	Position *Position `json:"position,omitempty"`
	ID       string    `json:"id"`
	URI      string    `json:"uri,omitempty"`
	Node     string    `json:"node,omitempty"`
}

type Page struct {
	Title    string `json:"title"`
	Markdown string `json:"markdown,omitempty"`
	AsOf     string `json:"asOf,omitempty"`
	Took     string `json:"took,omitempty"`
	Nodes    []Node `json:"nodes,omitempty"`
	TookAt   int64  `json:"tookAt,omitempty"`
}

type Node struct {
	Open     *Location `json:"open,omitempty"`
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Detail   string    `json:"detail,omitempty"`
	Icon     string    `json:"icon,omitempty"`
	Tip      string    `json:"tip,omitempty"`
	Acts     []Act     `json:"acts,omitempty"`
	Children []Node    `json:"children,omitempty"`
	// More means: ask again with Node set.
	More bool `json:"more,omitempty"`
}

type Act struct {
	Title   string `json:"title"`
	Command string `json:"command"`
	// Ask is a question put before the command runs.
	Ask  string          `json:"ask,omitempty"`
	Args json.RawMessage `json:"args,omitempty"`
}
