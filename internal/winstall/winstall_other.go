//go:build !windows

package winstall

import (
	"errors"
	"io"
)

var errWindows = errors.New("rtly self install and self uninstall are for Windows")

type Place struct{}

func Default() (*Place, error) { return &Place{}, nil }

func (*Place) Install(io.Writer, string, string) error { return errWindows }

func (*Place) Uninstall(io.Writer, string) error { return errWindows }

func (*Place) Updated(string, string) error { return nil }
