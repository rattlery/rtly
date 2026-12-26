package mcp

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
)

const (
	exitOK  = 0
	exitNet = 4
)

// Command runs "rtly mcp" and returns the exit code.
func Command(parent context.Context, version string, backend Backend) int {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt)
	defer stop()

	srv := &Server{Backend: backend, Hub: "", Version: version, listed: sync.Map{}}

	err := srv.Serve(ctx)
	if err != nil && ctx.Err() == nil {
		log.New(os.Stderr, "", 0).Println("rtly mcp:", err)

		return exitNet
	}

	return exitOK
}
