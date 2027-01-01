package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const builds = `{"targets":[{"id":1,"label":"//:outer"},{"id":2,"label":"//inner:inner"}],"actions":[
{"targetId":1,"arguments":["bin/rattle","interface","--crate-name","outer","--output","a.rti","top.rt"]},
{"targetId":2,"arguments":["bin/rattle","interface","--crate-name","inner","--output","b.rti",
"--codegen-output","b.rtc","inner/src/lib.rt"],"environmentVariables":[{"key":"K","value":"V"}]}]}`

// expanderOf runs no rtly, so its server needs none.
func expanderOf(projectDir func(string) string) *expander {
	child := Child{env: nil, leave: nil, Program: "", grace: 0}

	return newExpander(New("dev", child, projectDir))
}

func expandAsk(t *testing.T, file string) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(commandParams{
		Command:   commandExpand,
		Arguments: []CommandArgs{fileArgs(fileURI(file))},
	})
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

func TestExpandSaysWhereItCannotRun(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	found := expanderOf(func(string) string { return root })

	for want, can := range map[string]Can{
		noExpandSystem: {Trusted: true, Offline: false, Linux: false, Toolchain: false},
		noExpandTrust:  {Trusted: false, Offline: false, Linux: true, Toolchain: false},
	} {
		found.can = func(string) Can { return can }

		_, err := found.expand(t.Context(), expandAsk(t, filepath.Join(root, "top.rt")))
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

func TestExpandRunsWhatBazelRunsWithExpandInPlaceOfInterface(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	found := expanderOf(func(string) string { return root })
	found.can = func(string) Can { return Can{Trusted: true, Offline: false, Linux: true, Toolchain: true} }

	var ran []string

	found.read = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		ran = append(ran, args[0])

		switch args[0] {
		case infoVerb:
			return []byte(root + "\n"), nil
		case "cquery":
			return []byte("//dep:one (1a2b)\n@@rattle+//library/std:std (1a2b)\n"), nil
		}

		return []byte(builds), nil
	}
	found.build = func(_ context.Context, _ string, args ...string) error {
		ran = append(ran, strings.Join(args, " "))

		return nil
	}
	found.compile = func(_ context.Context, dir string, env, line []string) error {
		output := slices.Index(line, "--output") + 1
		ran = append(
			ran,
			dir,
			strings.Join(env, " "),
			strings.Join(slices.Delete(slices.Clone(line), output, output+1), " "),
		)

		return os.WriteFile(line[output], []byte("// inner/src/more.rt:1\n"), 0o600)
	}

	answer, err := found.expand(
		t.Context(),
		expandAsk(t, filepath.Join(root, "inner", "src", "more.rt")),
	)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"aquery",
		"cquery",
		"build --output_groups=code --norun_validations //inner:inner //dep:one @@rattle+//library/std:std",
		infoVerb,
		root,
		"K=V",
		"bin/rattle expand --crate-name inner --output inner/src/lib.rt",
	}
	if !slices.Equal(ran, want) {
		t.Errorf("%q", ran)
	}

	expanded(t, answer)
}

func expanded(t *testing.T, answer any) {
	t.Helper()

	said, ok := answer.(expandSaid)
	if !ok || said.Text != "// inner/src/more.rt:1\n" {
		t.Fatalf("%v", answer)
	}

	made, _ := PathOf(said.URI)

	err := os.Remove(made)
	if err != nil {
		t.Error(err)
	}
}

func TestExpandPicksTheCrateOfTheFile(t *testing.T) {
	t.Parallel()

	for file, want := range map[string]string{
		"top.rt": "//:outer", "other.rt": "//:outer", "inner/src/lib.rt": "//inner:inner",
	} {
		found, err := crateOf([]byte(builds), file)
		if err != nil || found.label != want {
			t.Errorf("%s: %v %q", file, err, found.label)
		}
	}

	_, err := crateOf([]byte(`{}`), "top.rt")
	if !errors.Is(err, errNoCrate) {
		t.Error(err)
	}
}

func TestExpandIsOfferedOnAMacroOnly(t *testing.T) {
	t.Parallel()

	const text = "#[derive(Clone)]\nfn f(a: u32) -> bool {\n    assert!(a != 1);\n    a != 2\n}\n"

	for word, want := range map[string]bool{"Clone": true, "assert": true, "a != 2": false, "fn": false} {
		if got := onMacro(text, strings.Index(text, word)); got != want {
			t.Errorf("%q: %t", word, got)
		}
	}
}

// CI sets the variable to a file of a real project, on Linux.
func TestExpandOfARealProject(t *testing.T) {
	t.Parallel()

	file := os.Getenv("RTLY_EXPAND_FILE")
	if file == "" {
		t.Skip("RTLY_EXPAND_FILE is not set")
	}

	found := expanderOf(filepath.Dir)
	found.can = func(string) Can { return Can{Trusted: true, Offline: false, Linux: true, Toolchain: true} }

	read, build, compile := found.read, found.build, found.compile
	found.read = func(ctx context.Context, root string, args ...string) ([]byte, error) {
		t.Log("bazel", args)

		return read(ctx, root, args...)
	}
	found.build = func(ctx context.Context, root string, args ...string) error {
		t.Log("bazel", args)

		return build(ctx, root, args...)
	}
	found.compile = func(ctx context.Context, dir string, env, line []string) error {
		t.Log(line)

		return compile(ctx, dir, env, line)
	}

	answer, err := found.expand(t.Context(), expandAsk(t, file))
	if err != nil {
		t.Fatal(err)
	}

	said, ok := answer.(expandSaid)
	if !ok || !strings.Contains(said.Text, "fn four") {
		t.Fatalf("%v", answer)
	}

	t.Log(said.Text)
}

func TestExpandSaysWhenThereIsNothingToShow(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	found := expanderOf(func(string) string { return root })
	found.can = func(string) Can { return Can{Trusted: true, Offline: false, Linux: true, Toolchain: true} }
	found.read = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == infoVerb {
			return []byte(root + "\n"), nil
		}

		return []byte(builds), nil
	}
	found.build = func(context.Context, string, ...string) error { return nil }
	found.compile = func(_ context.Context, _ string, _, line []string) error {
		return os.WriteFile(line[slices.Index(line, "--output")+1], nil, 0o600)
	}

	_, err := found.expand(
		t.Context(),
		expandAsk(t, filepath.Join(root, "inner", "src", "more.rt")),
	)
	if err == nil || err.Error() != noExpansion {
		t.Errorf("%v", err)
	}
}

func TestExpandShowsProgressThatCanBeStopped(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	found := expanderOf(func(string) string { return root })
	found.can = func(string) Can { return Can{Trusted: true, Offline: false, Linux: true, Toolchain: true} }
	found.server.progresses = true

	var sent bytes.Buffer

	found.server.out = &sent
	found.read = func(context.Context, string, ...string) ([]byte, error) { return []byte(builds), nil }
	found.build = func(ctx context.Context, _ string, _ ...string) error {
		found.server.notified(&message{
			Method: "window/workDoneProgress/cancel", ID: nil,
			Params: json.RawMessage(`{"token":"rtly-expand-progress-1"}`),
		})

		return ctx.Err()
	}

	_, err := found.expand(
		t.Context(),
		expandAsk(t, filepath.Join(root, "inner", "src", "more.rt")),
	)

	var failure *Error

	if !errors.As(err, &failure) || failure.Code != codeCancelled {
		t.Fatalf("%v", err)
	}

	found.server.flush()

	for _, want := range []string{
		"window/workDoneProgress/create", "the first run is slow", "without proving them", `"kind":"end"`,
	} {
		if !strings.Contains(sent.String(), want) {
			t.Errorf("no %q in %s", want, sent.String())
		}
	}
}
