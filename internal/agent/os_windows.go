package agent

import "golang.org/x/sys/windows"

func osName() string {
	info := windows.RtlGetVersion()

	return windowsName(info.MajorVersion, info.BuildNumber, info.ProductType)
}
