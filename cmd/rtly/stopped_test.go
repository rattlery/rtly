package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
)

// stopped runs args and ends the run right after its write number n of a project file.
func stopped(t *testing.T, write int, args ...string) bool {
	t.Helper()

	before := swap.Replaced
	defer func() { swap.Replaced = before }()

	stop := new(int)
	swap.Replaced = func(path string) {
		if !slices.Contains(
			[]string{config.FileName, lock.FileName, moduleFile},
			filepath.Base(path),
		) {
			return
		}

		write--
		if write == 0 {
			panic(stop)
		}
	}

	ran := false

	func() {
		defer func() {
			if got := recover(); got != nil && got != stop {
				panic(got)
			}
		}()

		mustRun(t, args...)

		ran = true
	}()

	return !ran
}

func apart(t *testing.T) string {
	t.Helper()

	cfg, err := config.Load(".")
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	var direct []string

	for _, row := range file.Packages {
		if !row.Direct {
			continue
		}

		direct = append(direct, row.Name)

		if rng := cfg.Ranges[row.Name]; rng != "" && !constraint.Match(rng, row.Version) {
			return row.Version + " is outside " + rng
		}
	}

	if !slices.Equal(direct, cfg.Dependencies) {
		return "rtly.lock has " + strings.Join(direct, " ") + ", rtly.toml has " +
			strings.Join(cfg.Dependencies, " ")
	}

	return ""
}

func TestAStoppedRunIsSeenAndRepaired(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, test := range []struct { //nolint:paralleltest // t.Chdir
		name  string
		want  string
		setup []string
		args  []string
	}{
		{"add a range", ver100, nil, []string{cmdAdd, libName + "@~1.0"}},
		{"add newest", ver110, nil, []string{cmdAdd, libName}},
		{"update latest", ver110, []string{cmdAdd, libName + "@~1.0"}, []string{cmdUpdate, flagLatest}},
		{"remove", "", []string{cmdAdd, libName}, []string{cmdRemove, libName}},
	} {
		t.Run(test.name, func(t *testing.T) {
			served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
				ver100: {
					Time:   time.Time{},
					Claims: provedClaims,
					Data:   fetchtest.TarWith(t, "module a\n"),
				},
				ver110: {
					Time:   time.Time{},
					Claims: provedClaims,
					Data:   fetchtest.TarWith(t, "module b\n"),
				},
			})

			for write := 1; ; write++ {
				runHub(t, served)
				writeFile(t, config.FileName, "# mine\n")
				writeFile(t, moduleFile, appModule)

				if test.setup != nil {
					mustRun(t, test.setup...)
				}

				if !stopped(t, write, test.args...) {
					return
				}

				notAhead(t, write)
				checkOrRepair(t, write, test.want)
			}
		})
	}
}

// notAhead is the order of the two writes: rtly.toml asks before rtly.lock holds.
func notAhead(t *testing.T, write int) {
	t.Helper()

	cfg, err := config.Load(".")
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range file.Packages {
		rng := cfg.Ranges[row.Name]
		if row.Direct && !slices.Contains(cfg.Dependencies, row.Name) ||
			rng != "" && !constraint.Match(rng, row.Version) && row.Version != ver100 {
			t.Fatal(
				"stopped after write",
				write,
				"and rtly.lock is ahead of rtly.toml:",
				row.Name,
				row.Version,
			)
		}
	}
}

func checkOrRepair(t *testing.T, write int, want string) {
	t.Helper()

	code, _, _ := runCLI(t, cmdLock, flagCheck)
	if code == exitOK {
		if got := apart(t); got != "" {
			t.Fatal("stopped after write", write, "and lock --check passes:", got)
		}
	}

	mustRun(t, cmdLock)
	mustRun(t, cmdLock, flagCheck)

	if got := apart(t); got != "" {
		t.Fatal("stopped after write", write, "and rtly lock leaves:", got)
	}

	pinned(t, write)

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	row, found := file.Find(libName)
	if found && want != "" && row.Version != want {
		t.Fatal("stopped after write", write, "and rtly lock took", row.Version, "not", want)
	}
}

func pinned(t *testing.T, write int) {
	t.Helper()

	file, err := lock.Read(".")
	if err == nil {
		err = bazel.Check(".", file)
	}

	if err != nil {
		t.Fatal("stopped after write", write, "and rtly lock leaves:", err)
	}
}

func twoReleases(t *testing.T) *fetchtest.Hub {
	t.Helper()

	return fetchtest.NewWith(t, "acme", "lib", releasesOf(map[string][]byte{
		ver100: fetchtest.TarWith(t, "module a\n"),
		ver110: fetchtest.TarWith(t, "module b\n"),
	}))
}

func bazelProject(t *testing.T, pin string) {
	t.Helper()
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, libName+pin)
	mustRun(t, cmdLock)
}

// seenByCheck fails when MODULE.bazel is behind rtly.lock or rtly.toml and lock --check passes.
func seenByCheck(t *testing.T, write int) {
	t.Helper()

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	asked := strings.Contains(read(t, config.FileName), ver110)
	old := strings.Contains(read(t, moduleFile), ver100)

	code, out, errText := runCLI(t, cmdLock, flagCheck)
	if code == exitOK && (bazel.Check(".", file) != nil || asked && old) {
		t.Fatal("stopped after write", write, "and lock --check passes:", out)
	}

	if code != exitOK {
		has(t, errText, "run rtly lock")
	}
}

//nolint:paralleltest // t.Chdir
func TestAStoppedUpdateLatestInABazelProjectIsReported(t *testing.T) {
	served := twoReleases(t)

	for write := 1; ; write++ {
		runHub(t, served)
		bazelProject(t, "@=1.0.0")

		if !stopped(t, write, cmdUpdate, flagLatest) {
			return
		}

		seenByCheck(t, write)
		mustRun(t, cmdLock)
		mustRun(t, cmdLock, flagCheck)
		pinned(t, write)
	}
}

func TestAStoppedAuditFixIsRepaired(t *testing.T) { //nolint:paralleltest // t.Chdir
	for write := 1; ; write++ {
		advisedLib(t, `{"versions":[]}`)
		writeFile(t, moduleFile, appModule)
		mustRun(t, cmdLock)

		if !stopped(t, write, cmdAudit, flagFix) {
			if write < 3 {
				t.Fatal("audit --fix wrote only", write-1)
			}

			return
		}

		mustRun(t, cmdLock)
		mustRun(t, cmdLock, flagCheck)

		if got := apart(t); got != "" {
			t.Fatal("stopped after write", write, got)
		}

		pinned(t, write)
	}
}

func TestAStoppedRunLeavesTheOtherProjectAlone(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := twoReleases(t)

	for write := 1; ; write++ {
		runHub(t, served)

		root := t.TempDir()
		one, two := filepath.Join(root, "one"), filepath.Join(root, "two")

		for _, dir := range []string{two, one} {
			put(t, filepath.Join(dir, config.FileName), "")
			t.Chdir(dir)
			bazelProject(t, "@=1.0.0")
		}

		other := read(
			t,
			filepath.Join(two, lock.FileName),
		) + read(
			t,
			filepath.Join(two, moduleFile),
		)

		if !stopped(t, write, cmdUpdate, flagLatest) {
			return
		}

		seenByCheck(t, write)
		t.Chdir(two)
		mustRun(t, cmdLock, flagCheck)

		if read(t, lock.FileName)+read(t, moduleFile) != other {
			t.Fatal("stopped after write", write, "and the other project changed")
		}
	}
}

func TestAFailedLockWriteLeavesTheOtherFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := twoReleases(t)

	for name, args := range map[string][]string{ //nolint:paralleltest // t.Chdir
		"update latest": {cmdUpdate, flagLatest},
		cmdAdd:          {cmdAdd, libName + "@1.1.0"},
	} {
		t.Run(name, func(t *testing.T) {
			runHub(t, served)
			bazelProject(t, "@=1.0.0")

			before := read(t, config.FileName) + read(t, moduleFile)
			spoilLockAfter(t, moduleFile)

			code, out, errText := runCLI(t, args...)
			if code == exitOK {
				t.Fatal(out, errText)
			}

			if got := read(t, config.FileName) + read(t, moduleFile); got != before {
				t.Fatal("a failed run changed the project:", got)
			}
		})
	}
}

//nolint:paralleltest // t.Chdir
func TestAStoppedUpdateOfAHandWrittenTransitiveDepIsRepaired(t *testing.T) {
	for _, args := range [][]string{{cmdUpdate}, {cmdUpdate, leafName}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) { stopHandWritten(t, args) })
	}
}

func stopHandWritten(t *testing.T, args []string) {
	t.Helper()

	for write := 1; ; write++ {
		served := fetchtest.NewWith(t, "acme", "leaf", releasesOf(map[string][]byte{
			ver100: fetchtest.TarManifest(t, "module a\n", "{}"),
			ver110: fetchtest.TarManifest(t, "module b\n", "{}"),
		}))
		old := depTar(t, ver100)
		served.AddReleases(t, libName, releasesOf(map[string][]byte{ver100: old}))
		runHub(t, served)
		writeFile(t, moduleFile, appModule)
		mustRun(t, cmdAdd, libName)

		err := bazel.Add(".", leafName, ver100)
		if err != nil {
			t.Fatal(err)
		}

		mustRun(t, cmdLock)
		leafIs(t, ver100)
		served.AddReleases(
			t,
			libName,
			releasesOf(map[string][]byte{ver100: old, ver110: depTar(t, ver110)}),
		)

		if !stopped(t, write, args...) {
			return
		}

		differs := bazel.Asks(".", leafName) != lockedAt(t, leafName)

		out := mustRun(t, cmdLock, flagCheck, "--offline")
		if differs && !strings.Contains(out, "MODULE.bazel asks for "+leafName) {
			t.Error("stopped after write", write, "and lock --check does not name it:", out)
		}

		mustRun(t, cmdLock)

		if got, want := bazel.Asks(".", leafName), lockedAt(t, leafName); got != want {
			t.Fatal("stopped after write", write, "and MODULE.bazel asks", got, "not", want)
		}
	}
}

// spoilLockAfter puts a folder where rtly.lock is, once name is written.
func spoilLockAfter(t *testing.T, name string) {
	t.Helper()

	before := swap.Replaced

	t.Cleanup(func() { swap.Replaced = before })

	done := false
	swap.Replaced = func(path string) {
		if done || filepath.Base(path) != name {
			return
		}

		done = true

		err := os.Remove(lock.FileName)
		if err != nil {
			t.Fatal(err)
		}

		put(t, filepath.Join(lock.FileName, "in the way"), "")
	}
}

func TestNoDependenciesLineRefusesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := twoReleases(t)

	for name, change := range map[string]func(t *testing.T){ //nolint:paralleltest // t.Chdir
		"no rtly.toml": func(t *testing.T) {
			t.Helper()

			err := os.Remove(config.FileName)
			if err != nil {
				t.Fatal(err)
			}
		},
		"no line": func(t *testing.T) {
			t.Helper()
			writeFile(t, config.FileName, "# mine\n")
		},
		"read-only, no line": func(t *testing.T) {
			t.Helper()
			writeFile(t, config.FileName, "# mine\n")

			err := os.Chmod(config.FileName, 0o400)
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() { _ = os.Chmod(config.FileName, 0o600) }) //nolint:errcheck // for cleanup
		},
	} {
		t.Run(name, func(t *testing.T) {
			runHub(t, served)
			mustRun(t, cmdAdd, libName)
			change(t)
			mustRun(t, cmdFetch, flagLocked)

			if name != "no rtly.toml" {
				mustRun(t, cmdLock)
			}
		})
	}
}

//nolint:paralleltest // t.Chdir
func TestAStoppedDowngradeInAFreshCheckoutIsWarnedOf(t *testing.T) {
	runHub(t, twoReleases(t))
	mustRun(t, cmdAdd, libName)

	if !stopped(t, 1, cmdAdd, libName+"@~1.0.0") {
		t.Fatal("the run was not stopped")
	}

	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	has(t, mustRun(t, cmdLock, flagCheck), "Warning: "+libName+" 1.1.0 is above the range ~1.0.0")
}
