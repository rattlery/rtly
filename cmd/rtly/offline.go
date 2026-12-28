package main

import (
	"io"
	"log"
	"os"
	"slices"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/say"
)

// takeOffline turns --offline into RTLY_OFFLINE for this run, on the commands that can do without.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func takeOffline(args []string) ([]string, func()) {
	keep := func() {}

	if len(args) > 1 && args[0] == flagOffline {
		args = append(slices.Clone(args[1:]), flagOffline)
	}

	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	}

	at := slices.Index(args[:end], flagOffline)
	word := commandWord(args)

	if at < 0 || !takesOffline(word) && !needsNetwork(word) {
		return args, keep
	}

	rest := slices.DeleteFunc(slices.Clone(args[:end]), func(arg string) bool {
		return arg == flagOffline
	})

	before, was := os.LookupEnv(agent.OfflineEnv)
	_ = os.Setenv(agent.OfflineEnv, "1") //nolint:errcheck // a fixed name and value

	return append(rest, args[end:]...), func() {
		if was {
			_ = os.Setenv(agent.OfflineEnv, before) //nolint:errcheck // it was set before
		} else {
			_ = os.Unsetenv(agent.OfflineEnv) //nolint:errcheck // a fixed name
		}
	}
}

func asksHub(name string) bool {
	switch name {
	case cmdAdd, cmdVerify, cmdFetch, cmdVendor, cmdUpdate, cmdRemove, cmdLock, cmdDiff, cmdInfo,
		cmdInstall, cmdToolchain:
		return true
	default:
		return false
	}
}

func takesOffline(name string) bool {
	switch name {
	case cmdList,
		cmdTree,
		cmdWhy,
		cmdTidy,
		cmdLicenses,
		cmdSBOM,
		cmdBump,
		cmdBuild,
		cmdDocs,
		cmdRun,
		cmdTest,
		cmdCheck,
		cmdSearch:
		return true
	default:
		return asksHub(name)
	}
}

func needsNetwork(name string) bool { return name == cmdOutdated || name == cmdAudit }

// offlineStop says what an offline run cannot do at all, since a saved answer would mislead.
func offlineStop(name string, stderr io.Writer) bool {
	if !agent.Offline() || !needsNetwork(name) {
		return false
	}

	log.New(say.Safe(stderr), "", 0).Printf(
		"rtly: %s needs the network, since it asks what is new: run it without --offline and %s",
		name, agent.OfflineEnv,
	)

	return true
}

func sayNotAsked(name string, stderr io.Writer) {
	if agent.Offline() && asksHub(name) {
		say.Printf(say.Safe(stderr), "rtly: offline, not asked: newer log state, disputes, "+
			"yanks, advisories and revoked keys. Run again once online.\n")
	}
}
