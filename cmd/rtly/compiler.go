package main

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	otherCompilerKey = "other_compiler"
	shortHashLen     = len("sha256:") + 16
)

type compilerRow struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Compiler string `json:"compiler_hash"`      //nolint:tagliatelle // as the hub names it
	Yours    string `json:"your_compiler_hash"` //nolint:tagliatelle // as compiler_hash
}

// compilerCheck gathers the versions a command brings in that another compiler proved.
type compilerCheck struct {
	local  map[string]string
	before lock.File
	rows   []compilerRow
}

type compilerKey struct{}

func checkingCompilers(ctx context.Context) (context.Context, *compilerCheck) {
	before, err := lock.Read(".")
	if err != nil {
		before = lock.File{Packages: nil}
	}

	check := &compilerCheck{local: map[string]string{}, before: before, rows: nil}

	return context.WithValue(ctx, compilerKey{}, check), check
}

// seeCompiler does nothing for a command that does not warn of another compiler.
func seeCompiler(ctx context.Context, name, version string, with fetch.ProvedWith) {
	if check, ok := ctx.Value(compilerKey{}).(*compilerCheck); ok {
		check.see(name, version, with)
	}
}

func (c *compilerCheck) see(name, version string, with fetch.ProvedWith) {
	if with.Publisher == "" && with.Rechecked == "" {
		return
	}

	if old, found := c.before.Find(name); found && old.Version == version {
		return
	}

	yours := c.yours(with.Rattlec)
	if yours == "" || yours == with.Publisher || yours == with.Rechecked {
		return
	}

	theirs := with.Rechecked
	if theirs == "" {
		theirs = with.Publisher
	}

	row := compilerRow{Name: name, Version: version, Compiler: theirs, Yours: yours}
	if !slices.Contains(c.rows, row) {
		c.rows = append(c.rows, row)
	}
}

func (c *compilerCheck) yours(rattlec string) string {
	got, read := c.local[rattlec]
	if !read {
		got = claims.ProjectCompiler(".", rattlec)
		c.local[rattlec] = got
	}

	return got
}

func shortHash(hash string) string {
	return safe(hash[:min(len(hash), shortHashLen)])
}

func (c *compilerCheck) say(deps env) {
	if len(c.rows) == 0 {
		return
	}

	deps.put(otherCompilerKey, c.rows)

	var names, theirs, yours []string

	for _, row := range c.rows {
		names = append(names, row.Name+" "+row.Version)

		if hash := shortHash(row.Compiler); !slices.Contains(theirs, hash) {
			theirs = append(theirs, hash)
		}

		if hash := shortHash(row.Yours); !slices.Contains(yours, hash) {
			yours = append(yours, hash)
		}
	}

	subject, owner := names[0]+" was", "its"
	if len(names) > 1 {
		listed := strings.Join(names[:min(len(names), shownNames)], ", ")
		if more := len(names) - shownNames; more > 0 {
			listed += " and " + strconv.Itoa(more) + " more"
		}

		subject, owner = strconv.Itoa(len(names))+" packages ("+listed+") were", "their"
	}

	say.Printf(
		deps.stdout,
		"Warning: %s proved with Rattle compiler %s, not yours (%s), "+
			"so %s proofs may have to run again and may not hold with yours.\n",
		subject,
		strings.Join(theirs, " and "),
		strings.Join(yours, " and "),
		owner,
	)
}
