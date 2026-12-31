package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAMisspeltConfigKeyIsNamed(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"local_compler = true\n":               "local_compler sets nothing: did you mean local_compiler?",
		"local-compiler = true\n":              "local-compiler sets nothing: did you mean local_compiler?",
		"Notices = false\n":                    "Notices sets nothing: did you mean notices?",
		"[toolchain]\nlocal_compiler = true\n": "toolchain.local_compiler sets nothing: did you mean local_compiler above",
		"colour = false\n": "colour sets nothing: it knows local_compiler, download_compiler, " +
			"notices, proxy_login and stats",
		"proxy-login = true\n": "proxy-login sets nothing: did you mean proxy_login?",
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, noticeDir, "config.toml")

		err := os.MkdirAll(filepath.Dir(path), noticeDirPerm)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(path, []byte(text), lockPerm)
		if err != nil {
			t.Fatal(err)
		}

		got := userConfig(dir)
		if len(got.faults) != 1 || !strings.Contains(got.faults[0].Error(), want) ||
			got.badLocal != nil {
			t.Error(text, got.faults, got.badLocal)
		}
	}
}
