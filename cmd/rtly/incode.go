package main

import (
	"context"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

var codePath = regexp.MustCompile(`^[A-Za-z_]\w*(::[A-Za-z_]\w*)+$`)

// codeExample is a public function of the one library of the release, as rtly docs lists it,
// or "" when none is certain.
func codeExample(ctx context.Context, deps env, res *fetch.Result, spent *time.Duration) string {
	left := nameWait - *spent
	if isQuiet(ctx) || agent.Offline() || left <= 0 {
		return ""
	}

	owner, name := lock.SplitName(res.Name)

	// With several libraries rtly add puts none into the deps.
	libs, err := claims.Libraries(filepath.Join(packagesDir, owner, name, res.Version))
	if err != nil || len(libs) != 1 {
		return ""
	}

	library := libs[0][strings.LastIndex(libs[0], ":")+1:]

	start := time.Now()
	defer func() { *spent += time.Since(start) }()

	asked, cancel := context.WithTimeout(ctx, left)
	defer cancel()

	text, err := askContracts(asked, deps, res, "")
	if err != nil {
		return ""
	}

	return firstFunction(text, library+"::")
}

func firstFunction(text, under string) string {
	_, items := readDocs(text)
	for i := range items {
		item := &items[i]
		if item.sure && item.Kind == "function" && codePath.MatchString(item.Name) &&
			strings.HasPrefix(item.Name, under) {
			return item.Name
		}
	}

	return ""
}

func sayInCode(out io.Writer, name, example string) {
	if example == "" {
		say.Printf(out, "Its functions, as your code names them: rtly docs %s\n", name)

		return
	}

	say.Printf(
		out,
		"In your code, name its functions by path, such as %s. All of them: rtly docs %s\n",
		example,
		name,
	)
}
