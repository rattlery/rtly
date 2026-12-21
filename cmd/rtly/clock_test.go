package main

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
)

var (
	fakeMu     sync.Mutex    //nolint:gochecknoglobals // shared fake clock
	fakeOffset time.Duration //nolint:gochecknoglobals // shared fake clock
)

func TestMain(m *testing.M) {
	cache, err := os.MkdirTemp("", "rtly-cache-")
	if err != nil {
		panic(err)
	}

	defer os.RemoveAll(cache) //nolint:errcheck // temp cleanup

	err = os.Setenv(fetch.CacheEnv, cache)
	if err != nil {
		panic(err)
	}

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
