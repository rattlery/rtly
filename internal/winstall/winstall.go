// Package winstall registers rtly with Windows for the current user.
package winstall

import "errors"

// ErrNotOurs means this copy of rtly was not put here by rtly self install.
var ErrNotOurs = errors.New(
	"this rtly was not installed by rtly self install, so nothing was removed. " +
		"Remove it the way you installed it",
)
