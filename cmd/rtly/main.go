// Command rtly is the Rattlery client.
package main

import (
	"io"
	"log"
	"os"
	"runtime/debug"

	"github.com/rattlery/rtly/internal/mcp"
)

const (
	exitOK    = 0
	exitUsage = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}

	return info.Main.Version
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "mcp" {
		return mcp.Command(buildVersion(), nil)
	}

	if len(args) == 1 && args[0] == "version" {
		log.New(stdout, "", 0).Println("rtly", buildVersion())

		return exitOK
	}

	log.New(stderr, "", 0).Println("usage: rtly version")

	return exitUsage
}
