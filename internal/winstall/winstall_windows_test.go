package winstall_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/winstall"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	entry   = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Rattlery.rtly`
	other   = `%SystemRoot%\tools;C:\bin`
	newest  = "0.91.0"
	running = "rtly.exe"
)

func newPlace(t *testing.T) *winstall.Place {
	t.Helper()

	root := `Software\rattlery-test-` + rand.Text()

	t.Cleanup(func() {
		for _, sub := range []string{
			`\` + entry,
			`\Software\Microsoft\Windows\CurrentVersion\Uninstall`,
			`\Software\Microsoft\Windows\CurrentVersion`, `\Software\Microsoft\Windows`,
			`\Software\Microsoft`, `\Software`, `\Environment`, "",
		} {
			err := registry.DeleteKey(registry.CURRENT_USER, root+sub)
			if err != nil && !errors.Is(err, registry.ErrNotExist) {
				t.Error(err)
			}
		}
	})

	folder := filepath.Join(t.TempDir(), "rtly", "bin")

	return &winstall.Place{
		Hive: registry.CURRENT_USER, Prefix: root + `\`, Folder: folder, Standard: folder,
		NoPath: false, Notify: func() {}, PID: os.Getpid(),
	}
}

func closeKey(t *testing.T, key registry.Key) {
	t.Helper()

	err := key.Close()
	if err != nil {
		t.Error(err)
	}
}

type stored struct {
	value string
	kind  uint32
}

func text(t *testing.T, here *winstall.Place, sub, name string) stored {
	t.Helper()

	key, err := registry.OpenKey(here.Hive, here.Prefix+sub, registry.QUERY_VALUE)
	if err != nil {
		return stored{value: "", kind: 0}
	}

	defer closeKey(t, key)

	value, kind, err := key.GetStringValue(name)
	if err != nil {
		return stored{value: "", kind: 0}
	}

	return stored{value: value, kind: kind}
}

func seedPath(t *testing.T, here *winstall.Place) {
	t.Helper()

	key, _, err := registry.CreateKey(here.Hive, here.Prefix+"Environment", registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}

	defer closeKey(t, key)

	err = key.SetExpandStringValue("Path", other)
	if err != nil {
		t.Fatal(err)
	}
}

func source(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), running)

	err := os.WriteFile(path, []byte(content), 0o700) //nolint:gosec // a program must be runnable
	if err != nil {
		t.Fatal(err)
	}

	return path
}

func TestInstallUpdateUninstall(t *testing.T) {
	t.Parallel()

	here := newPlace(t)
	seedPath(t, here)

	for _, version := range []string{"v0.90.0", newest} {
		err := here.Install(io.Discard, source(t, version), version)
		if err != nil {
			t.Fatal(err)
		}
	}

	target := filepath.Join(here.Folder, running)

	got, err := os.ReadFile(target) //nolint:gosec // a temporary file
	if err != nil || string(got) != newest {
		t.Fatalf("installed %q %v", got, err)
	}

	path := text(t, here, "Environment", "Path")
	if path.value != other+";"+here.Folder || path.kind != registry.EXPAND_SZ {
		t.Fatalf("PATH %q of type %d", path.value, path.kind)
	}

	for name, want := range map[string]string{
		"DisplayName": "rtly", "Publisher": "Rattlery", "DisplayVersion": newest,
		"InstallLocation": here.Folder, "QuietUninstallString": `"` + target + `" self uninstall`,
	} {
		if value := text(t, here, entry, name).value; value != want {
			t.Errorf("%s is %q, want %q", name, value, want)
		}
	}

	checkUpdated(t, here, source(t, "elsewhere"), newest)
	checkUpdated(t, here, target, "0.92.0")

	checkUninstall(t, here, target)
}

func checkUninstall(t *testing.T, here *winstall.Place, target string) {
	t.Helper()

	err := here.Uninstall(io.Discard, source(t, "elsewhere"))
	if err == nil {
		t.Fatal("removed a copy that is not ours")
	}

	err = here.Uninstall(io.Discard, target)
	if err != nil {
		t.Fatal(err)
	}

	path := text(t, here, "Environment", "Path")
	name := text(t, here, entry, "DisplayName").value
	_, err = os.Stat(filepath.Dir(here.Folder))

	if path.value != other || path.kind != registry.EXPAND_SZ || name != "" || !os.IsNotExist(err) {
		t.Fatalf("left PATH %q, entry %q, folder %v", path.value, name, err)
	}
}

func checkUpdated(t *testing.T, here *winstall.Place, exe, want string) {
	t.Helper()

	err := here.Updated(exe, "0.92.0")
	if err != nil {
		t.Fatal(err)
	}

	if value := text(t, here, entry, "DisplayVersion").value; value != want {
		t.Fatalf("after %s updated the version is %s, want %s", exe, value, want)
	}
}

func TestUpdateRegistersAnUnlistedStandardCopy(t *testing.T) {
	t.Parallel()

	here := newPlace(t)
	seedPath(t, here)

	elsewhere := source(t, "by hand")

	err := here.Updated(elsewhere, newest)
	if err != nil || text(t, here, entry, "DisplayName").value != "" {
		t.Fatalf("listed a copy outside the standard folder: %v", err)
	}

	target := filepath.Join(here.Standard, running)

	err = errors.Join(os.MkdirAll(here.Standard, 0o750), os.Rename(elsewhere, target))
	if err != nil {
		t.Fatal(err)
	}

	err = here.Updated(target, "v"+newest)
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"DisplayName": "rtly", "DisplayVersion": newest, "InstallLocation": here.Standard,
		"QuietUninstallString": `"` + target + `" self uninstall`,
	} {
		if value := text(t, here, entry, name).value; value != want {
			t.Errorf("%s is %q, want %q", name, value, want)
		}
	}

	if path := text(t, here, "Environment", "Path").value; path != other {
		t.Fatalf("an update changed PATH to %q", path)
	}
}

func TestInstallLeavesTheOtherEntry(t *testing.T) {
	t.Parallel()

	here := newPlace(t)

	err := here.Install(io.Discard, source(t, "one"), newest)
	if err != nil {
		t.Fatal(err)
	}

	first := here.Folder
	here.Folder = filepath.Join(t.TempDir(), "second")
	here.NoPath = true

	var out strings.Builder

	err = here.Install(&out, source(t, "two"), "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	folder := text(t, here, entry, "InstallLocation").value
	if folder != first || !strings.Contains(out.String(), "left as it is") {
		t.Fatalf("entry now %s: %s", folder, out.String())
	}
}

func runningCopy(t *testing.T) (*winstall.Place, []byte, *exec.Cmd) {
	t.Helper()

	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}

	ping, err := os.ReadFile(filepath.Join(system, "PING.EXE")) //nolint:gosec // a system file
	if err != nil {
		t.Fatal(err)
	}

	here := newPlace(t)

	err = here.Install(io.Discard, source(t, string(ping)), newest)
	if err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(here.Folder, running)
	//nolint:gosec // the copy made above
	cmd := exec.CommandContext(t.Context(), target, "-n", "4", "127.0.0.1")
	//nolint:exhaustruct_v5 // the zero values are the defaults
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}

	err = cmd.Start()
	if err != nil {
		t.Fatal(err)
	}

	here.PID = cmd.Process.Pid

	return here, ping, cmd
}

func TestUninstallWhileRunning(t *testing.T) {
	t.Parallel()

	here, ping, cmd := runningCopy(t)
	target := filepath.Join(here.Folder, running)

	err := here.Install(io.Discard, source(t, string(ping)), "1.0.0")
	if err != nil {
		t.Fatalf("install over a running copy: %v", err)
	}

	err = here.Uninstall(io.Discard, target)
	if err != nil {
		t.Fatal(err)
	}

	err = cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}

	for range 100 {
		_, err = os.Stat(filepath.Dir(here.Folder))
		if os.IsNotExist(err) {
			return
		}

		time.Sleep(200 * time.Millisecond)
	}

	//nolint:errcheck // for the message
	left, _ := filepath.Glob(filepath.Join(here.Folder, "*"))
	t.Fatalf("left %v", left)
}

func TestAHeldFileDoesNotKeepTheOthers(t *testing.T) {
	t.Parallel()

	here, _, cmd := runningCopy(t)
	target := filepath.Join(here.Folder, running)

	// An open file cannot be deleted, and it sorts before the renamed program.
	held, err := os.Create(target + ".old0") //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	err = here.Uninstall(&out, target)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out.String(), held.Name()) {
		t.Error("what is deleted later is not named:", out.String())
	}

	err = cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}

	for range 100 {
		_, err = os.Stat(target + ".old-uninstall")
		if os.IsNotExist(err) {
			break
		}

		time.Sleep(200 * time.Millisecond)
	}

	if !os.IsNotExist(err) {
		t.Error("one held file kept the renamed program:", err)
	}

	err = held.Close()
	if err != nil {
		t.Fatal(err)
	}
}
