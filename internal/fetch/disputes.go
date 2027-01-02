package fetch

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/say"
)

type undecidedKey struct{}

// Undecided is the versions whose disputes a run that refuses them could not look up.
type Undecided struct {
	specs []string
	mu    sync.Mutex
}

// Gather returns a context in which those versions are kept.
func (u *Undecided) Gather(ctx context.Context) context.Context {
	return context.WithValue(ctx, undecidedKey{}, u)
}

func notLookedUp(ctx context.Context, spec string) {
	kept, ok := ctx.Value(undecidedKey{}).(*Undecided)
	if !ok || ctx.Err() != nil {
		return
	}

	kept.mu.Lock()
	defer kept.mu.Unlock()

	if !slices.Contains(kept.specs, spec) {
		kept.specs = append(kept.specs, spec)
	}
}

// Tell names them all in one line, and says nothing when there are none.
func (u *Undecided) Tell(out io.Writer) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if len(u.specs) == 0 {
		return
	}

	slices.Sort(u.specs)

	noun := "packages"
	if len(u.specs) == 1 {
		noun = "package"
	}

	say.Printf(say.Safe(out), "Warning: refuse_disputed = true, but disputes could not be checked "+
		"for %d %s: %s. Run rtly audit to check again.\n",
		len(u.specs), noun, strings.Join(u.specs, ", "))
}
