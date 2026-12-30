package lsp

import "github.com/rattlery/rtly/internal/ide"

// Place is where in a document a feature is asked.
type Place struct {
	// File is nil in rtly.toml.
	File   *ide.File
	Now    *ide.Snapshot
	Doc    Document
	Offset int
}

// Can is what may be done for a document.
type Can struct{ Trusted, Offline, Linux, Toolchain bool }

// Range is two positions of a document.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type TextEdit struct {
	NewText string `json:"newText"`
	Range   Range  `json:"range"`
}

type WorkspaceEdit struct {
	Changes map[string][]TextEdit `json:"changes"`
}
