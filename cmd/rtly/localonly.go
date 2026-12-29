package main

import (
	"context"
	"os"

	"github.com/rattlery/rtly/internal/agent"
)

const flagLocalCompiler = "--local-compiler"

// takeLocalCompiler reads the flag, or else the user's config when the variable says nothing.
// The last result says what is wrong with the config file.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func takeLocalCompiler(args []string) ([]string, func(), userSettings) {
	before, had := os.LookupEnv(agent.LocalCompilerEnv)
	rest, restore := takeSwitch(args, flagLocalCompiler, agent.LocalCompilerEnv, buildsSomething)
	// A "n" at the download question sets the variable too.
	back := func() {
		restore()

		if had {
			_ = os.Setenv(agent.LocalCompilerEnv, before) //nolint:errcheck // the value it had
		} else {
			_ = os.Unsetenv(agent.LocalCompilerEnv) //nolint:errcheck // a fixed name
		}
	}

	config := userSettings{
		localCompiler: false,
		notices:       true,
		stats:         true,
		proxyLogin:    false,
		badLocal:      nil,
		faults:        nil,
	}

	dir, err := os.UserConfigDir()
	if err == nil {
		config = userConfig(dir)
	}

	// The variable and the flag win over the file.
	if os.Getenv(agent.LocalCompilerEnv) != "" {
		config.badLocal = nil
	} else if config.localCompiler {
		setForRun(agent.LocalCompilerEnv)
	}

	return rest, back, config
}

// badLocalKey carries a local_compiler that cannot be taken to where a download would start.
type badLocalKey struct{}

func unsettled(ctx context.Context) error {
	bad, ok := ctx.Value(badLocalKey{}).(error)
	if !ok {
		return nil
	}

	return bad
}

func buildsSomething(name string) bool {
	switch name {
	case cmdBuild, cmdRun, cmdInstall, cmdTest, cmdCheck, cmdClaims, cmdPublish, cmdRecheck,
		cmdToolchain:
		return true
	default:
		return false
	}
}
