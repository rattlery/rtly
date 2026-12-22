package initman_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInferCutsTheFirstParagraphAtASentence(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("word ", 40) + "end."

	for readme, want := range map[string]string{
		"# t\n\nA frame library\nfor Rattle.\n\nMore.\n":                         "A frame library for Rattle.",
		"# t\n\nShort one. Second\n" + long + "\n":                               "Short one.",
		"# t\n\n" + long + "\n\nShort paragraph.\n":                              strings.Repeat("word ", 38) + "word...",
		"<p>\n  inside html\n</p>\n\n```\ncode();\n```\n\n**Bold** [link](u).\n": "Bold link.",
		"Fast frames. Run lazy queries,\n- join\n":                               "Fast frames.",
		"Fast \U00002014 and \"safe\" \U00002192 ok\U00002026\n":                 "Fast - and 'safe' -> ok...",
	} {
		dir := project(t)
		put(t, dir, "README.md", readme)

		opts := options()
		opts.Description = ""

		_, err := initman.Infer(t.Context(), dir, opts)
		if opts.Description != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", readme, opts.Description, err)
		}
	}
}
