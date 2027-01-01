package main

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleRunsTheProgramItHolds(t *testing.T) {
	t.Parallel()

	for goos, platform := range map[string]string{
		"windows": "win32", "darwin": "darwin", "linux": "linux",
	} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			bin, out := filepath.Join(dir, "bin"), filepath.Join(dir, "out", "rtly.mcpb")

			err := os.WriteFile(bin, []byte("program"), 0o600)
			if err != nil {
				t.Fatal(err)
			}

			err = run([]string{
				"-bin",
				bin,
				"-os",
				goos,
				"-version",
				"1.2.3",
				"-license",
				bin,
				"-notices",
				bin,
				"-out",
				out,
			})
			if err != nil {
				t.Fatal(err)
			}

			check(t, out, platform)
		})
	}
}

func check(t *testing.T, path, platform string) {
	t.Helper()

	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = archive.Close() }) //nolint:errcheck // read only

	data, err := fs.ReadFile(archive, "manifest.json")
	if err != nil {
		t.Fatal(err)
	}

	var got manifest

	err = json.Unmarshal(data, &got)
	if err != nil {
		t.Fatal(err)
	}

	command := strings.TrimPrefix(got.Server.MCPConfig.Command, "${__dirname}/")

	_, err = fs.Stat(archive, "THIRD-PARTY-NOTICES.txt")
	if err != nil {
		t.Fatal(err)
	}

	info, err := fs.Stat(archive, command)
	if err != nil {
		t.Fatal(err)
	}

	if command != got.Server.EntryPoint || info.Mode().Perm() != execMode {
		t.Errorf("command %q, mode %v", command, info.Mode())
	}

	if got.Version != "1.2.3" || got.Compatibility.Platforms[0] != platform {
		t.Errorf("version %q, platforms %v", got.Version, got.Compatibility.Platforms)
	}
}
