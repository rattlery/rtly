package gaps

import (
	"github.com/rattlery/rtly/internal/ide"
)

// Param is an input that Try takes.
type Param struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Params are the parameters in the order Try takes them, each with its type as written.
func Params(file *ide.File, item *ide.Item) []Param {
	out := []Param{}

	careful(func() {
		head := file.Text[item.Whole.Start:item.Body.Start]
		read := &function{
			body:    nil,
			result:  nil,
			params:  nil,
			names:   nil,
			mutable: nil,
			written: nil,
			slots:   0,
		}
		scan(head).header(item.Name, read)

		for index, spelled := range read.written {
			out = append(out, Param{Name: read.names[index], Type: spelled})
		}
	})

	return out
}
