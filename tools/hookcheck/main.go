package main

import (
	"context"
	"io"
	"log"
	"os"
)

const (
	exitOK       = 0
	exitFindings = 1
	exitUsage    = 2
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stderr))
}

func run(ctx context.Context, args []string, stderr io.Writer) int {
	out := log.New(stderr, "", 0)

	if len(args) == 0 {
		return usage(out)
	}

	switch args[0] {
	case "guard":
		return runGuard(ctx, args[1:], out)
	case "subject":
		return runSubject(args[1:], out)
	default:
		return usage(out)
	}
}

func usage(out *log.Logger) int {
	out.Println("usage: hookcheck guard [--all-history]")
	out.Println("       hookcheck subject --style conventional|plain FILE")

	return exitUsage
}
