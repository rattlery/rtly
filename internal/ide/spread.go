package ide

import (
	"runtime"

	"golang.org/x/sync/errgroup"
)

func spread(count int, each func(int)) {
	var group errgroup.Group

	group.SetLimit(runtime.GOMAXPROCS(0))

	for index := range count {
		group.Go(func() error {
			defer func() { _ = recover() }() //nolint:errcheck // whoever needs the result meets the panic again

			each(index)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // nothing returns an error
}
