//go:build !windows

package rootcred

func Load() ([]byte, error) { return nil, ErrPlatform }

func Store([]byte) error { return ErrPlatform }
