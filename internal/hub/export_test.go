package hub

import "time"

func SetCallWait(wait time.Duration) func() {
	before := callWait
	callWait = wait

	return func() { callWait = before }
}
