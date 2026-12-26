package main

import (
	"bytes"
	"context"
	"strconv"
	"testing"
)

func TestPublishInCIWarnsOfLittleMemory(t *testing.T) {
	const (
		lowFile = "low"
		source  = "proofs"
		small   = "MemTotal:        8000000 kB\n"
		said    = "Warning: This machine has 7.6 GB of memory and proving the standard library " +
			"needs about 16 GB, so GitHub may cut the job off. " +
			"Use a runner with 16 GB, or a public repository.\n"
	)

	onCI := strconv.FormatBool(true)

	t.Chdir(t.TempDir())
	put(t, "proofs/a.rattle", "")
	put(t, "bare/README.md", "")
	put(t, lowFile, small)
	put(t, "enough", "MemTotal:       16000000 kB\n")

	for _, one := range []struct{ name, ci, meminfo, dir, want string }{
		{"below", onCI, lowFile, source, said},
		{"above", onCI, "enough", source, ""},
		{"no CI", "", lowFile, source, ""},
		{"unreadable", onCI, "absent", source, ""},
		{"nothing to prove", onCI, lowFile, "bare", ""},
	} {
		t.Setenv("GITHUB_ACTIONS", one.ci)
		t.Setenv("GITLAB_CI", "")

		var out bytes.Buffer

		host := machine{goos: goosLinux, goarch: goarchAMD64, cpuinfo: "", meminfo: one.meminfo}
		deps := env{
			stdin: nil, stdout: &out, errlog: nil, progress: nil, client: nil, canPublish: true,
		}

		warnMemory(context.WithValue(context.Background(), machineKey{}, host), deps, one.dir)

		if out.String() != one.want {
			t.Errorf("%s: %q", one.name, out.String())
		}
	}
}
