//go:build race

package ide_test

import "time"

// The race detector slows an answer many times over, so this only catches a runaway one.
const slowest = 3 * time.Second
