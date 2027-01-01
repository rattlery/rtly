package gaps

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/ide"
)

type compiled struct {
	Name  string         `json:"name"`
	Kind  string         `json:"kind"`
	Src   string         `json:"src"`
	Calls []compiledCall `json:"calls"`
}

type compiledCall struct {
	Out string   `json:"out"`
	In  []string `json:"in"`
}

// recorded is what the Rattle compiler's own programs printed for each call.
func recorded(t *testing.T) []compiled {
	t.Helper()

	raw, err := os.ReadFile("testdata/compiled.json")
	if err != nil {
		t.Fatal(err)
	}

	var out []compiled

	err = json.Unmarshal(raw, &out)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

// evaluated is what the evaluator gives for one call, and false where it does not read it.
func evaluated(src string, inputs []string) (string, bool) {
	file := ide.Read("lib.rt", src)
	source := NewFinder().Source(file)

	for index := range file.Items {
		if item := &file.Items[index]; item.Name == "f" {
			var out string

			read := careful(func() {
				called := source.subject(item).called
				values := make([]value, len(inputs))

				for at, text := range inputs {
					values[at] = written(text, called.params[at])
				}

				given, panics, late := run(called, values, time.Now().Add(time.Second))
				need(!late)

				out = "panic"
				if !panics {
					out = given.show(called.result)
				}
			})

			return out, read
		}
	}

	return "", false
}

func TestAsTheCompilerRanIt(t *testing.T) {
	t.Parallel()

	functions := recorded(t)
	if len(functions) < 300 {
		t.Fatal("only", len(functions), "functions")
	}

	for _, one := range functions {
		for _, call := range one.Calls {
			got, read := evaluated(one.Src, call.In)
			if !read || got != call.Out {
				t.Error(
					one.Name,
					one.Kind,
					call.In,
					"gives",
					got,
					read,
					"and the compiler",
					call.Out,
				)
			}
		}
	}
}
