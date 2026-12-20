// Package doctor is a stub until the doctor agent's branch lands.
package doctor

import (
	"context"
	"io"
)

const exitUnsupported = 5

func Run(_ context.Context, _ io.Writer) int { return exitUnsupported }
