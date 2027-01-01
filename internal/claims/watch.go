package claims

import (
	"context"
	"slices"
)

// Watch adds flags to each build and hears what each one said.
type Watch struct {
	Said  func(args []string, out string)
	Flags []string
}

type watchKey struct{}

func Watching(ctx context.Context, watch *Watch) context.Context {
	return context.WithValue(ctx, watchKey{}, watch)
}

func Watched(ctx context.Context) *Watch {
	if watch, found := ctx.Value(watchKey{}).(*Watch); found {
		return watch
	}

	return &Watch{Said: func([]string, string) {}, Flags: nil}
}

// over puts the flags after the verb.
func (w *Watch) over(args []string) []string {
	return slices.Concat(args[:1], w.Flags, args[1:])
}
