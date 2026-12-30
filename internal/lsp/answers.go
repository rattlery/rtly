package lsp

type Command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}

type Completion struct {
	TextEdit   *TextEdit `json:"textEdit,omitempty"`
	Label      string    `json:"label"`
	Detail     string    `json:"detail,omitempty"`
	SortText   string    `json:"sortText,omitempty"`
	InsertText string    `json:"insertText,omitempty"`
	Kind       int       `json:"kind,omitempty"`
	// Format is 2 when the text is a snippet.
	Format int `json:"insertTextFormat,omitempty"`
}

type Action struct {
	Edit      *WorkspaceEdit `json:"edit,omitempty"`
	Command   *Command       `json:"command,omitempty"`
	Title     string         `json:"title"`
	Kind      string         `json:"kind,omitempty"`
	Preferred bool           `json:"isPreferred,omitempty"`
}

type Lens struct {
	Command *Command `json:"command,omitempty"`
	Range   Range    `json:"range"`
}

type Hint struct {
	Label        string   `json:"label"`
	Tooltip      string   `json:"tooltip,omitempty"`
	Position     Position `json:"position"`
	PaddingLeft  bool     `json:"paddingLeft,omitempty"`
	PaddingRight bool     `json:"paddingRight,omitempty"`
}
