package fetch

import "time"

func SetSmallWait(wait time.Duration) func() {
	old := smallWait
	smallWait = wait

	return func() { smallWait = old }
}
