package main

import "testing"

func TestNoSpellingIsSuggestedThatTheHubLacks(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := signedHub(t, nil)
	runHub(t, served)

	for _, typed := range []string{"github.com/BurntSushi/ripgrep", "BurntSushi/ripgrep"} {
		for _, command := range []string{cmdAdd, cmdInfo} {
			code, out, errText := runCLI(t, command, typed)
			if code != exitUsage {
				t.Fatal(command, typed, code, out, errText)
			}

			has(t, errText, `Rattlery has no package for "`+typed+`". Try: rtly search ripgrep`)
			lacks(t, errText, "github.com/burntsushi")
		}
	}

	served.Package = `{"name":"github.com/acme/app"}`
	_, _, errText := runCLI(t, cmdAdd, "github.com/Acme/App")
	has(t, errText, "it is written github.com/acme/app")
}
