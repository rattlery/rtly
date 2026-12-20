// Package fetch is a stub until the fetch agent's branch lands.
package fetch

import (
	"context"
	"errors"
)

var ErrStub = errors.New("not built yet")

func Add(_ context.Context, _, _, _ string) error { return ErrStub }
