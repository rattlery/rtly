package toolchain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/selfupdate"
)

// nothingToCompare gives the command in the form the system's usual shell takes.
func nothingToCompare(goos string) error {
	command := "RTLY_LOCAL_COMPILER=0 rtly toolchain compare"
	if goos == "windows" {
		command = "$env:RTLY_LOCAL_COMPILER=0; rtly toolchain compare"
	}

	return fetch.Fail( //nolint:wrapcheck // worded here
		ErrRefused,
		"no toolchain of ours is on this machine to compare with, and rtly is set to download none: "+
			"run "+command,
	)
}

// Stated is a version of our signed package and the hashes it states.
type Stated struct {
	Info      *Info
	Version   string
	Installed bool
}

const offlineCompare = "no toolchain of ours is on this machine to compare with, and --offline " +
	"downloads none: run rtly toolchain compare without it"

// Published reads the installed copy when there is one. Otherwise it downloads the package and
// installs nothing.
func Published(ctx context.Context, opts *Options) (*Stated, error) {
	installed := installedStated(opts.Root, opts.Pin)
	if installed != nil {
		return installed, nil
	}

	if agent.LocalCompiler() {
		return nil, nothingToCompare(runtime.GOOS)
	}

	text := Package
	if opts.Pin != "" {
		text += "@" + opts.Pin
	}

	opts.Hub.AnyTier = true

	got, err := opts.Hub.Fetch(ctx, opts.Dir, text)
	if err != nil && opts.Hub.Offline {
		return nil, fetch.Fail(fetch.ErrNetwork, offlineCompare) //nolint:wrapcheck // worded here
	}

	if err != nil {
		return nil, hubError(err)
	}

	work, err := os.MkdirTemp("", "rtly-compare-")
	if err != nil {
		return nil, unwritable(os.TempDir(), err)
	}

	var info *Info

	stage := filepath.Join(work, "unpacked")

	err = fetch.Extract(got.Data, stage)
	if err != nil {
		err = hubError(err)
	} else {
		info, err = readInfo(stage)
	}

	err = errors.Join(err, os.RemoveAll(work))
	if err != nil {
		return nil, err
	}

	return &Stated{Info: info, Version: got.Version, Installed: false}, nil
}

// installedStated is the pinned version installed here, or the newest one without a pin.
func installedStated(root, pin string) *Stated {
	var best *Stated

	for _, slot := range slots(root) {
		version := readMarker(slot).Version
		if pin != "" && version != pin || best != nil && !selfupdate.Newer(version, best.Version) {
			continue
		}

		info, err := readInfo(slot)
		if err == nil {
			best = &Stated{Info: info, Version: version, Installed: true}
		}
	}

	return best
}

// Sum is the hash of one file, written as toolchain.json writes it.
func Sum(path string) (string, error) {
	sum, err := fileSum(path)

	return hashPrefix + sum, err
}
