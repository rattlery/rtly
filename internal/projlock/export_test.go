package projlock

import "time"

// SetWaits shortens when the first and the next word about a wait come.
func SetWaits(first, next time.Duration) func() {
	before, after := quiet, again
	quiet, again = first, next

	return func() { quiet, again = before, after }
}
