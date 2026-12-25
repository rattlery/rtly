package main

import (
	"strings"
	"testing"
)

const bumpedPatch = "1.0.1"

func TestBumpSkipsACommentedVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	bumpFolder(t)

	module := "module(\n    name = \"lib\",\n    # version = \"0.9.0\" was the last\n" +
		"    version = \"1.0.0\",\n)\n"
	writeFile(t, moduleFile, module)

	code, out, errText := runCLI(t, cmdBump, bumpPatch)
	want := strings.Replace(module, ver100, bumpedPatch, 1)

	if got := contents(t, moduleFile); code != exitOK || got != want {
		t.Errorf("code %d, out %q, err %q, module %q", code, out, errText, got)
	}
}

func TestBumpReadsBracketsAndBothQuotes(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, module := range []string{
		"module(\n    name = \"lib\",  # the (core) library\n    version = \"1.0.0\",\n)\n",
		"module(name = 'lib', version = '1.0.0')\n",
		"module(name = \"a) # b\", version = \"1.0.0\", bazel_compatibility = [\">=8.0.0\"])\n",
		"\"\"\"\nmodule(version = \"0.1.0\")\n\"\"\"\nmodule(version = \"1.0.0\")\n",
	} {
		bumpFolder(t)
		writeFile(t, moduleFile, module)

		code, _, errText := runCLI(t, cmdBump, bumpPatch)
		want := strings.Replace(module, ver100, bumpedPatch, 1)

		if got := contents(t, moduleFile); code != exitOK || got != want {
			t.Errorf("%q: code %d, err %q, module %q", module, code, errText, got)
		}
	}
}

func TestBumpChangesNothingWhenUnsure(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, module := range []string{
		"V = \"1.0.0\"\nmodule(name = \"lib\", version = V)\n",
		"module(\"lib\", \"1.0.0\")\n",
		"module(name = \"lib\", version = \"1.0\" + \".0\")\n",
		"module(name = \"lib\", **ARGS)\n",
		"module(name = \"lib\", version = \"1.0.0\"\n",
		"m = module\nm(version = \"1.0.0\")\n",
		"m\x00o\x00d\x00",
	} {
		bumpFolder(t)
		writeFile(t, moduleFile, module)

		code, _, errText := runCLI(t, cmdBump, bumpPatch)
		if code != exitRefused || !strings.Contains(errText, "cannot tell which version") ||
			contents(t, moduleFile) != module || contents(t, "rattlery.json") != bumpManifest {
			t.Errorf("%q: code %d, err %q", module, code, errText)
		}
	}
}

func TestBumpTakesOnlyWhatPublishTakes(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, asked := range []string{"1.1.0-RC.1", "2.0.0-Beta.1", "1.1.0-" + strings.Repeat("a", 200)} {
		bumpFolder(t)

		code, _, errText := runCLI(t, cmdBump, asked)
		if code != exitUsage || contents(t, moduleFile) != bumpModule ||
			contents(t, "rattlery.json") != bumpManifest {
			t.Errorf("%s: code %d, err %q", asked, code, errText)
		}
	}
}

func TestBumpWarnsWhenNotNewer(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, asked := range []string{ver100, "0.9.0"} {
		bumpFolder(t)

		code, out, errText := runCLI(t, cmdBump, asked)
		if code != exitOK || !strings.Contains(out, asked+" is not newer than "+ver100) {
			t.Errorf("%s: code %d, out %q, err %q", asked, code, out, errText)
		}
	}
}

func TestBumpRefusesAnOddManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, manifest := range []string{
		`{"version":1.0}`,
		`{"version":null}`,
		`{"version":"1.0.0"} <<<<<<< HEAD`,
		`{"version":"1.0.0","version":"1.0.0"}`,
	} {
		bumpFolder(t)
		writeFile(t, "rattlery.json", manifest)

		code, _, errText := runCLI(t, cmdBump, bumpPatch)
		if code != exitRefused || contents(t, moduleFile) != bumpModule ||
			contents(t, "rattlery.json") != manifest {
			t.Errorf("%s: code %d, err %q", manifest, code, errText)
		}
	}
}
