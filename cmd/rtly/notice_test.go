package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNoticeStaysQuietWhereItShould(t *testing.T) {
	t.Parallel()

	vars := map[string]string{}
	note := notice{
		env:       func(name string) string { return vars[name] },
		configDir: t.TempDir(), cacheDir: t.TempDir(), now: time.Now(),
	}
	args := []string{cmdList}

	if !note.allowed(args, true) || note.allowed(args, false) ||
		note.allowed([]string{cmdList, flagJSON}, true) || note.allowed([]string{cmdMCP}, true) {
		t.Fatal("rules")
	}

	for _, name := range []string{"CI", noNoticeEnv} {
		vars[name] = "1"
		if note.allowed(args, true) {
			t.Fatal(name)
		}

		delete(vars, name)
	}

	dueOnceADay(t, note)

	dir := filepath.Join(note.configDir, noticeDir)

	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(dir, "config.toml"), "notices = false\n")

	if note.allowed(args, true) {
		t.Fatal("config")
	}
}

func dueOnceADay(t *testing.T, note notice) {
	t.Helper()

	if !note.due() || note.due() {
		t.Fatal("once a day")
	}

	note.now = note.now.Add(noticeEvery + time.Minute)
	if !note.due() {
		t.Fatal("next day")
	}
}
