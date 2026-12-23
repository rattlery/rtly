//go:build !windows

package agent

import (
	"os"
	"runtime"
)

func osName() string {
	switch runtime.GOOS {
	case "linux":
		data, err := os.ReadFile("/etc/os-release")
		if err != nil {
			data, err = os.ReadFile("/usr/lib/os-release")
		}

		if err == nil {
			return linuxName(string(data))
		}
	case "darwin":
		data, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
		if err == nil {
			return macName(string(data))
		}
	default:
	}

	return unknown
}
