package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/say"
)

const flagReport = "--report"

// writeCheckReport writes the proof report of the check just run, where it got as far as checking.
func writeCheckReport(deps env, got *answer) error {
	if !got.ran {
		return nil
	}

	files, err := lsp.WriteReport(got.root, &got.report)
	if err != nil {
		return fmt.Errorf("write the proof report: %w", err)
	}

	names := make([]string, 0, len(files))

	for _, file := range files {
		name, err := filepath.Rel(got.root, file)
		if err != nil {
			name = file
		}

		names = append(names, filepath.ToSlash(name))
	}

	say.Printf(deps.stdout, "Wrote the proof report: %s\n", strings.Join(names, ", "))

	return nil
}
