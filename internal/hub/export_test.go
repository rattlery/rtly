package hub

import "time"

func SetCallWait(wait time.Duration) (restore func()) {
	before := callWait
	callWait = wait

	return func() { callWait = before }
}
