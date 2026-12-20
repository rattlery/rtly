// Package verify is a stub until the verify agent's branch lands.
package verify

import (
	"context"
	"errors"
)

var ErrStub = errors.New("not built yet")

func All(_ context.Context, _, _ string) error { return ErrStub }
