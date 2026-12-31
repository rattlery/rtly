package lsp

import (
	"context"
	"maps"

	"github.com/rattlery/rtly/internal/ide"
)

// ForNames gives a server what names answer, and hands back their hover.
func ForNames(server *Server) func(context.Context, string, string, int) string {
	registerNames(server)

	added := server.features[len(server.features)-1]
	maps.Copy(server.Requests, added.Requests)

	return func(ctx context.Context, dir, path string, offset int) string {
		read, err := ide.Open(dir).Wait(ctx)
		if err != nil {
			return err.Error()
		}

		return added.Hover(ctx, Place{
			File: read.File(
				path,
			),
			Now:    read,
			Doc:    Document{URI: "", Path: path, Text: "", Version: 0},
			Offset: offset,
		})
	}
}
