package winstall

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Rattlery.rtly`
	envKey       = "Environment"
	program      = "rtly.exe"
	location     = "InstallLocation"
	pathValue    = "Path"
	pathAdded    = "PathAdded"
	dirPerm      = 0o750
	execPerm     = 0o700
)

// Place is where an install goes. Tests point every field away from the real user.
type Place struct {
	Notify   func()
	Prefix   string
	Folder   string
	Standard string
	Hive     registry.Key
	PID      int
	NoPath   bool
}

var errNoLocal = errors.New("LOCALAPPDATA is not set")

type owner int

const (
	notOurs owner = iota
	ours
	oursWithPath
)

type userPath struct {
	value string
	key   registry.Key
	kind  uint32
}

// Default is the current user's place, the folder install.ps1 uses.
func Default() (*Place, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return nil, errNoLocal
	}

	standard := filepath.Join(local, "rtly", "bin")

	folder := os.Getenv("RTLY_INSTALL")
	if folder == "" {
		folder = standard
	}

	folder, err := filepath.Abs(folder)
	if err != nil {
		return nil, fmt.Errorf("find the install folder: %w", err)
	}

	return &Place{
		Hive: registry.CURRENT_USER, Prefix: "", Folder: folder, Standard: standard,
		NoPath: os.Getenv("RTLY_NO_MODIFY_PATH") == "1", Notify: notify, PID: os.Getpid(),
	}, nil
}

// Install copies the program at source into the folder and registers it.
func (p *Place) Install(out io.Writer, source, version string) error {
	target := filepath.Join(p.Folder, program)

	err := p.copyTo(source, target)
	if err != nil {
		return err
	}

	say.Printf(out, "Installed rtly %s to %s\n", version, target)

	added, err := p.addPath(out)
	if err != nil {
		return err
	}

	return p.register(out, target, strings.TrimPrefix(version, "v"), added)
}

// Updated records the version on disk, and registers an unlisted copy in the standard folder.
func (p *Place) Updated(exe, version string) error {
	folder := filepath.Dir(exe)
	version = strings.TrimPrefix(version, "v")

	if p.entry(folder) == notOurs {
		if !same(folder, p.Standard) {
			return nil
		}

		return p.register(io.Discard, exe, version, 0)
	}

	key, err := registry.OpenKey(p.Hive, p.Prefix+uninstallKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("write the uninstall entry: %w", err)
	}

	defer key.Close() //nolint:errcheck // nothing is buffered

	err = errors.Join(
		key.SetStringValue("DisplayVersion", version),
		key.SetDWordValue("EstimatedSize", sizeKB(exe)),
	)
	if err != nil {
		return fmt.Errorf("write the uninstall entry: %w", err)
	}

	return nil
}

// Uninstall removes the copy at exe, its PATH entry and its uninstall entry.
func (p *Place) Uninstall(out io.Writer, exe string) error {
	folder := filepath.Dir(exe)
	had := p.entry(folder)

	if had == notOurs && !same(folder, p.Folder) {
		return ErrNotOurs
	}

	pathKept := p.dropPath(had, folder)

	later, err := p.removeProgram(exe)
	if err != nil {
		return errors.Join(pathKept, err)
	}

	if had != notOurs {
		err = registry.DeleteKey(p.Hive, p.Prefix+uninstallKey)
		if err != nil {
			pathKept = errors.Join(pathKept, fmt.Errorf("remove the uninstall entry: %w. "+
				"Delete HKCU\\%s yourself", err, p.Prefix+uninstallKey))
		}
	}

	config, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("find the config folder: %w", err)
	}

	say.Printf(out, "Removed rtly from %s\n"+
		"Kept your settings and keys in %s, and a saved login in Windows Credential Manager.\n",
		folder, filepath.Join(config, "rtly"))

	if len(later) > 0 {
		say.Printf(out, "Windows deletes these once rtly has ended. Delete any that stays:\n  %s\n",
			strings.Join(later, "\n  "))
	}

	return pathKept
}

func (p *Place) dropPath(had owner, folder string) error {
	if had != oursWithPath && !same(folder, p.Standard) {
		return nil
	}

	err := p.removePath(folder)
	if err != nil {
		return fmt.Errorf("%w. Take %s out of your PATH yourself", err, folder)
	}

	return nil
}

func (p *Place) copyTo(source, target string) error {
	if same(source, target) {
		return nil
	}

	binary, err := os.ReadFile(source) //nolint:gosec // the running program
	if err != nil {
		return fmt.Errorf("read %s: %w", source, err)
	}

	err = os.MkdirAll(p.Folder, dirPerm)
	if err != nil {
		return fmt.Errorf("make %s: %w", p.Folder, err)
	}

	_, err = os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		err = os.WriteFile(target, binary, execPerm) //nolint:gosec // a program must be runnable

		return errors.Join(err)
	}

	return selfupdate.Replace(target, binary, "windows") //nolint:wrapcheck // worded by selfupdate
}

func (p *Place) register(out io.Writer, target, version string, added uint32) error {
	key, _, err := registry.CreateKey(
		p.Hive,
		p.Prefix+uninstallKey,
		registry.QUERY_VALUE|registry.SET_VALUE,
	)
	if err != nil {
		return fmt.Errorf("write the uninstall entry: %w", err)
	}

	defer key.Close() //nolint:errcheck // nothing is buffered

	other, _, _ := key.GetStringValue(location) //nolint:errcheck // a new entry has none
	if other != "" && !same(other, filepath.Dir(target)) && exists(filepath.Join(other, program)) {
		say.Printf(
			out,
			"The Windows app entry belongs to the rtly in %s and was left as it is.\n",
			other,
		)

		return nil
	}

	uninstall := `"` + target + `" self uninstall`
	texts := map[string]string{
		"DisplayName":          "rtly",
		"DisplayVersion":       version,
		"Publisher":            "Rattlery",
		location:               filepath.Dir(target),
		"DisplayIcon":          target,
		"UninstallString":      uninstall,
		"QuietUninstallString": uninstall,
		"URLInfoAbout":         "https://rattlery.dev",
		"HelpLink":             "https://rattlery.dev/commands",
		"InstallDate":          time.Now().Format("20060102"),
		"Comments":             "The Rattle package manager",
	}

	numbers := map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": sizeKB(target)}
	if added > 0 {
		numbers[pathAdded] = added
	}

	for name, value := range texts {
		err = errors.Join(err, key.SetStringValue(name, value))
	}

	for name, value := range numbers {
		err = errors.Join(err, key.SetDWordValue(name, value))
	}

	if err != nil {
		return fmt.Errorf("write the uninstall entry: %w", err)
	}

	return nil
}

func (p *Place) entry(folder string) owner {
	key, err := registry.OpenKey(p.Hive, p.Prefix+uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return notOurs
	}

	defer key.Close() //nolint:errcheck // read only

	had, _, err := key.GetStringValue(location)
	if err != nil || !same(had, folder) {
		return notOurs
	}

	added, _, err := key.GetIntegerValue(pathAdded)
	if err == nil && added == 1 {
		return oursWithPath
	}

	return ours
}

func (p *Place) removeProgram(exe string) ([]string, error) {
	folder := filepath.Dir(exe)

	//nolint:errcheck // a fixed pattern
	files, _ := filepath.Glob(filepath.Join(folder, program+".old*"))
	files = slices.DeleteFunc(files, func(name string) bool { return os.Remove(name) == nil })

	empty := []string{folder}
	if strings.EqualFold(filepath.Base(filepath.Dir(folder)), "rtly") {
		empty = append(empty, filepath.Dir(folder))
	}

	aside := exe + ".old-uninstall"

	err := swap.RetryProgram(func() error {
		gone := os.Remove(exe)
		if gone == nil || errors.Is(gone, os.ErrNotExist) {
			return nil
		}

		// Windows cannot delete a running program, so it is renamed now and deleted once it ends.
		moved := os.Rename(exe, aside)
		if moved == nil {
			files = append(files, aside)
		}

		return moved //nolint:wrapcheck // worded below
	})
	if err != nil {
		return nil, fmt.Errorf("remove %s: %w. Close every program that runs rtly, "+
			"then uninstall again or delete the file yourself", exe, err)
	}

	if len(files) > 0 {
		return files, p.deleteLater(files, empty)
	}

	for _, dir := range empty {
		_ = os.Remove(dir) //nolint:errcheck // a folder with other files stays
	}

	return nil, nil
}

func (p *Place) deleteLater(files, folders []string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("find the system folder: %w", err)
	}

	const script = "Wait-Process -Id $env:RTLY_PID -ErrorAction SilentlyContinue; " +
		"$env:RTLY_GONE -split '\\|' | ForEach-Object { try { [IO.File]::Delete($_) } catch {} }; " +
		"$env:RTLY_EMPTY -split '\\|' | ForEach-Object { try { [IO.Directory]::Delete($_) } catch {} }"

	//nolint:gosec,noctx // a fixed script that has to outlive this process
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = system

	cmd.Env = append(
		os.Environ(),
		fmt.Sprintf(
			"RTLY_PID=%d",
			p.PID,
		),
		"RTLY_GONE="+strings.Join(files, "|"),
		"RTLY_EMPTY="+strings.Join(folders, "|"),
	)
	//nolint:exhaustruct_v5 // the zero values are the defaults
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}

	err = cmd.Start()
	if err != nil {
		return fmt.Errorf("delete %s later: %w. Delete it yourself", strings.Join(files, ", "), err)
	}

	return errors.Join(cmd.Process.Release())
}

func (p *Place) userPath() (userPath, error) {
	key, _, err := registry.CreateKey(
		p.Hive,
		p.Prefix+envKey,
		registry.QUERY_VALUE|registry.SET_VALUE,
	)
	if err != nil {
		return userPath{}, fmt.Errorf("open your PATH: %w", err)
	}

	value, kind, err := key.GetStringValue(pathValue)
	if errors.Is(err, registry.ErrNotExist) {
		return userPath{value: "", key: key, kind: registry.EXPAND_SZ}, nil
	}

	if err != nil {
		return userPath{}, errors.Join(fmt.Errorf("read your PATH: %w", err), key.Close())
	}

	return userPath{value: value, key: key, kind: kind}, nil
}

func (p *Place) setPath(path userPath, value string) error {
	set := path.key.SetExpandStringValue
	if path.kind == registry.SZ {
		set = path.key.SetStringValue
	}

	err := set(pathValue, value)
	if err != nil {
		return fmt.Errorf("write your PATH: %w", err)
	}

	p.Notify()

	return nil
}

func (p *Place) addPath(out io.Writer) (uint32, error) {
	if p.NoPath {
		say.Printf(out, "Your PATH is untouched.\n")

		return 0, nil
	}

	path, err := p.userPath()
	if err != nil {
		return 0, err
	}

	defer path.key.Close() //nolint:errcheck // nothing is buffered

	if slices.ContainsFunc(strings.Split(path.value, ";"), isEntry(p.Folder)) {
		return 0, nil
	}

	err = p.setPath(path, strings.TrimPrefix(strings.TrimRight(path.value, ";")+";"+p.Folder, ";"))
	if err != nil {
		return 0, err
	}

	say.Printf(out, "Added %s to your user PATH. New terminals find rtly.\n", p.Folder)

	return 1, nil
}

func (p *Place) removePath(folder string) error {
	path, err := p.userPath()
	if err != nil {
		return err
	}

	defer path.key.Close() //nolint:errcheck // nothing is buffered

	entries := strings.Split(path.value, ";")
	if !slices.ContainsFunc(entries, isEntry(folder)) {
		return nil
	}

	return p.setPath(path, strings.Join(slices.DeleteFunc(entries, isEntry(folder)), ";"))
}

func isEntry(folder string) func(string) bool {
	return func(entry string) bool {
		expanded, err := registry.ExpandString(entry)
		if err != nil {
			expanded = entry
		}

		return entry != "" && strings.EqualFold(filepath.Clean(expanded), filepath.Clean(folder))
	}
}

func same(first, second string) bool {
	if strings.EqualFold(filepath.Clean(first), filepath.Clean(second)) {
		return true
	}

	one, errOne := os.Stat(first)
	two, errTwo := os.Stat(second)

	return errOne == nil && errTwo == nil && os.SameFile(one, two)
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func sizeKB(path string) uint32 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}

	return uint32((info.Size() + 1023) / 1024) //nolint:gosec,mnd // a program is far below 4 TiB
}

func notify() {
	const (
		broadcast     = 0xffff
		settingChange = 0x001a
		abortIfHung   = 0x0002
		millis        = 5000
	)

	name, err := windows.UTF16PtrFromString(envKey)
	if err != nil {
		return
	}

	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	//nolint:errcheck,gosec // a program that misses it reads PATH at its next start
	send.Call(broadcast, settingChange, 0, uintptr(unsafe.Pointer(name)), abortIfHung, millis, 0)
}
