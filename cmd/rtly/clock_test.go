package main

import (
	"context"
	"os"
	"os/exec"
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
	runDir     string        //nolint:gochecknoglobals // removed after the last test
)

func TestMain(m *testing.M) {
	if code, ok := fakeBazel(); ok {
		os.Exit(code)
	}

	if key := os.Getenv(asRtlyEnv); key != "" {
		os.Exit(asRtly(key))
	}

	cache, err := os.MkdirTemp("", "rtly-cache-")
	if err != nil {
		panic(err)
	}

	defer os.RemoveAll(cache) //nolint:errcheck // temp cleanup

	// No test may read or change the AI agents of whoever runs it.
	thisHome = homeIn(filepath.Join(cache, "home"))

	runDir = cache

	quickGit(cache)

	// No test may read or change the settings of whoever runs it.
	for _, name := range []string{"AppData", "XDG_CONFIG_HOME"} {
		err = os.Setenv(name, filepath.Join(cache, "config"))
		if err != nil {
			panic(err)
		}
	}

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

// quickGit keeps the git config, hooks and signing key of whoever runs the tests out of them.
func quickGit(cache string) {
	config := filepath.Join(cache, "gitconfig")
	text := "[user]\n\tname = t\n\temail = t@example.invalid\n[core]\n\tlongpaths = true\n"

	err := os.WriteFile(config, []byte(text), 0o600)
	if err == nil {
		err = os.Setenv("GIT_CONFIG_GLOBAL", config)
	}

	git, missing := exec.LookPath("git")
	if err == nil && missing == nil {
		// Windows probes every PATH folder for each program it starts.
		err = os.Setenv("PATH", filepath.Dir(git)+string(filepath.ListSeparator)+os.Getenv("PATH"))
	}

	if err != nil {
		panic(err)
	}
}
