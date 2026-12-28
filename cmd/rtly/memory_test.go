package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strconv"
	"strings"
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
	put(t, "proofs/MODULE.bazel", "")
	put(t, "proofs/BUILD.bazel", `rattle_library(name = "a", srcs = ["a.rt"])`)
	put(t, "proofs/a.rt", "")
	put(t, "bare/README.md", "")
	put(t, lowFile, small)
	put(t, "enough", "MemTotal:       16000000 kB\n")

	put(t, "sold as 16", "MemTotal:       16373000 kB\n")
	put(t, "twelve", "MemTotal:       13107200 kB\n")

	for _, one := range []struct{ name, ci, meminfo, dir, want string }{
		{"a little under 16", onCI, "sold as 16", source, ""},
		{"twelve", onCI, "twelve", source, strings.Replace(said, "7.6", "12.5", 1)},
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

func TestTestAndCheckInCIWarnOfLittleMemory(t *testing.T) {
	ctx := testProject(t)
	t.Setenv("GITHUB_ACTIONS", strconv.FormatBool(true))

	low := filepath.Join(t.TempDir(), "meminfo")
	put(t, low, "MemTotal:        8000000 kB\n")

	host := thisMachine(ctx)
	host.meminfo = low
	ctx = context.WithValue(ctx, machineKey{}, host)

	var argv []string

	ctx = fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)

	for _, command := range []string{cmdTest, cmdCheck} {
		has(t, rtlyIn(ctx, t, exitOK, command), "Warning: This machine has 7.6 GB of memory")
	}
}
