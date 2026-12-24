package projlock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows removes no open file, so the removal fails while another run has this one.
func remove(file *os.File, path string) {
	_ = file.Close()    //nolint:errcheck // closing drops the lock
	_ = os.Remove(path) //nolint:errcheck // another run has it
	removeFolder(filepath.Dir(path))
}

func vanishing(path string, err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED) && deletePending(path)
}

// deletePending asks the native call, since Win32 reports a pending delete as access denied.
func deletePending(path string) bool {
	full, err := filepath.Abs(path)
	if err != nil {
		return false
	}

	name, err := windows.NewNTUnicodeString(nativePath(full))
	if err != nil {
		return false
	}

	//nolint:exhaustruct_v5 // the name only
	asked := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	asked.Length = uint32(unsafe.Sizeof(asked))

	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

	var handle windows.Handle

	err = windows.NtCreateFile(
		&handle, windows.FILE_READ_ATTRIBUTES, &asked, new(windows.IO_STATUS_BLOCK), nil, 0,
		share, windows.FILE_OPEN, 0, 0, 0,
	)
	if err == nil {
		_ = windows.CloseHandle(handle) //nolint:errcheck // nothing was written
	}

	return errors.Is(err, windows.STATUS_DELETE_PENDING)
}

func nativePath(full string) string {
	if rest, found := strings.CutPrefix(full, `\\?\`); found {
		return `\??\` + rest
	}

	if rest, found := strings.CutPrefix(full, `\\`); found {
		return `\??\UNC\` + rest
	}

	return `\??\` + full
}

func tryLock(file *os.File) (bool, error) {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY

	// Windows bars others from reading locked bytes, so the lock sits far past the holder's name.
	far := &windows.Overlapped{OffsetHigh: 1} //nolint:exhaustruct_v5 // the offset only

	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, far)

	return errors.Is(err, windows.ERROR_LOCK_VIOLATION), err
}
