package fetch_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

var (
	fakeMu     sync.Mutex    //nolint:gochecknoglobals // shared fake clock
	fakeOffset time.Duration //nolint:gochecknoglobals // shared fake clock
)

func TestMain(m *testing.M) {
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
