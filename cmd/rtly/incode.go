package main

import (
	"context"
	"io"
	"regexp"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

var codePath = regexp.MustCompile(`^[A-Za-z_]\w*(::[A-Za-z_]\w*)+$`)

// codeExample is a path the claims of the release name, or "" when they name none or cannot be read.
func codeExample(ctx context.Context, deps env, res *fetch.Result) string {
	client, err := newFetch(deps)
	if err != nil {
		return ""
	}

	client.Warnings, client.Notes, client.Progress = nil, nil, nil

	asked, cancel := context.WithTimeout(ctx, nameWait)
	defer cancel()

	owner, name := lock.SplitName(res.Name)

	got, err := client.Claims(asked, fetch.Spec{Owner: owner, Name: name, Version: res.Version})
	if err != nil {
		return ""
	}

	for i := range got.Properties {
		if path := got.Properties[i].Covers; codePath.MatchString(path) {
			return path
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
