// Package rootcred keeps the root private key in the operator's Windows Credential Manager.
package rootcred

import "errors"

const Target = "rattlery/root-key"

var (
	ErrMissing  = errors.New("no root key stored in Credential Manager: " + Target)
	ErrPlatform = errors.New("the key store needs Windows")
)
