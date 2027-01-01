package record

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
)

var (
	moduleDeclared  = regexp.MustCompile(`^module\(`)
	packageDeclared = regexp.MustCompile(`^\s*"name"\s*:`)
)

// spot is a line of a file of the project.
type spot struct {
	file string
	line int
}

// place is the true line for a finding that names no file, and "" where there is none: the line
// that declares a target left out, and for the whole check the line that declares the project.
func (p *Proof) place(text string) spot {
	left, ofTarget := strings.CutPrefix(text, leftWords)
	if !ofTarget {
		if line := p.lineOf("MODULE.bazel", moduleDeclared); line > 0 {
			return spot{file: "MODULE.bazel", line: line}
		}

		if line := p.lineOf("rattlery.json", packageDeclared); line > 0 {
			return spot{file: "rattlery.json", line: line}
		}

		return spot{file: "", line: 0}
	}

	label, _, _ := strings.Cut(left, " ")
	folder, name, named := strings.Cut(strings.TrimPrefix(label, "//"), ":")

	if !named || !strings.HasPrefix(label, "//") {
		return spot{file: "", line: 0}
	}

	// Bazel reads BUILD only where there is no BUILD.bazel.
	build := path.Join(folder, "BUILD.bazel")

	_, err := fs.Stat(p.Project, build)
	if err != nil {
		build = path.Join(folder, "BUILD")
	}

	declared := regexp.MustCompile(`^[^#]*\bname\s*=\s*["']` + regexp.QuoteMeta(name) + `["']`)
	if line := p.lineOf(build, declared); line > 0 {
		return spot{file: build, line: line}
	}

	return spot{file: "", line: 0}
}

// lineOf is the number of the first line of a file that matches, and 0 where none does.
func (p *Proof) lineOf(name string, wanted *regexp.Regexp) int {
	text, err := fs.ReadFile(p.Project, name)
	if err != nil {
		return 0
	}

	number := 0

	for line := range strings.Lines(string(text)) {
		number++

		if wanted.MatchString(line) {
			return number
		}
	}

	return 0
}
