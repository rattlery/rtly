package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/zalando/go-keyring"
)

const deadAddress = "http://127.0.0.1:1"

var (
	fakeMu     sync.Mutex    //nolint:gochecknoglobals // shared fake clock
	fakeOffset time.Duration //nolint:gochecknoglobals // shared fake clock
)

func TestMain(m *testing.M) {
	if code, ok := fakeBazel(); ok {
		os.Exit(code)
	}

	cache, err := os.MkdirTemp("", "rtly-cache-")
	if err != nil {
		panic(err)
	}

	defer os.RemoveAll(cache) //nolint:errcheck // temp cleanup

	// No test may read or change the AI agents of whoever runs it.
	thisHome = homeIn(filepath.Join(cache, "home"))

	// No test may trim or clean the Bazel cache of whoever runs it.
	bazel.AccountHome = func() (string, error) { return cache, nil }

	err = os.Setenv(fetch.CacheEnv, cache)
	if err != nil {
		panic(err)
	}

	for _, name := range []string{"RTLY_HUB", "RTLY_FILES"} {
		err = os.Setenv(name, deadAddress)
		if err != nil {
			panic(err)
		}
	}

	keyring.MockInit()

	hub.Now = func() time.Time {
		fakeMu.Lock()
		defer fakeMu.Unlock()

		return time.Now().Add(fakeOffset)
	}
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		fakeMu.Lock()
		defer fakeMu.Unlock()

		fakeOffset += delay

		return true
	}

	m.Run()
}
