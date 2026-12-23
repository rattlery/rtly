package initman_test

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

const thisRtly = "0.13.1"

func workflowWith(t *testing.T, dir, pattern, with string) string {
	t.Helper()

	rel, err := initman.WriteCI(dir, githubHost, thisRtly)
	if err != nil {
		t.Fatal(err)
	}

	text := regexp.MustCompile(pattern).
		ReplaceAllString(read(t, filepath.Join(dir, rel)), with)
	put(t, dir, rel, text)

	return filepath.Join(dir, rel)
}

func TestInitCIKeepsPinsNoReleaseWrote(t *testing.T) {
	t.Parallel()

	for name, change := range map[string][2]string{
		"checkout":      {`checkout@[0-9a-f]{40}`, "checkout@" + strings.Repeat("1", 40)},
		"action":        {`action@[0-9a-f]{40}`, "action@" + strings.Repeat("1", 40)},
		"older version": {`version: v0.13.1`, "version: v0.12.0"},
	} {
		dir := t.TempDir()
		path := workflowWith(t, dir, change[0], change[1])
		before := read(t, path)

		_, err := initman.WriteCI(dir, githubHost, thisRtly)
		if !errors.Is(err, initman.ErrCIOurs) || read(t, path) != before {
			t.Errorf("%s: %v", name, err)
		}

		_, err = initman.UpdateCI(dir, githubHost, thisRtly)
		if err != nil || strings.Contains(read(t, path), change[1]) {
			t.Errorf("%s: not replaced: %v", name, err)
		}
	}
}

func TestInitCINeverGoesBackToAnOlderRtly(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := workflowWith(t, dir, `version: v0.13.1`, "version: v0.14.2")
	before := read(t, path)

	_, err := initman.WriteCI(dir, githubHost, thisRtly)
	if !errors.Is(err, initman.ErrCINewer) || read(t, path) != before {
		t.Error(err)
	}

	_, err = initman.UpdateCI(dir, githubHost, thisRtly)
	if err != nil || !strings.Contains(read(t, path), "version: v"+thisRtly) {
		t.Error(err)
	}
}

func TestInitCIUpdatesWhatAnOlderReleaseWrote(t *testing.T) {
	t.Parallel()

	for version, action := range map[string]string{
		"0.11.0": "ffa9571a0763aef2eba47808ecddcc0aeacfbfb2 # v0.4.0",
		"0.12.0": "5e2135b595effd25b7af56672db7ff50c8c527c5 # v0.3.0",
		"0.13.0": "d7540e2e4995c2899967c2eb1f12ae3d419799d5 # v0.4.1",
		"0.13.1": "a4d0bd0eaafd2812792021f276a031a72a882453 # v0.4.2",
	} {
		dir := t.TempDir()
		path := workflowWith(t, dir, `action@[0-9a-f]{40} # v[0-9.]+`, "action@"+action)
		put(t, dir, filepath.Join(".github", "workflows", "rattlery.yml"),
			strings.Replace(read(t, path), "version: v"+thisRtly, "version: v"+version, 1))

		_, err := initman.WriteCI(dir, githubHost, thisRtly)
		if err != nil || !strings.Contains(read(t, path), "version: v"+thisRtly) {
			t.Error(version, err)
		}
	}
}
