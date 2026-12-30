package agent

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

// A variable, so the rtly that the language server starts names the editor too.
const editorEnv = "RTLY_EDITOR"

const (
	otherEditor   = "other"
	jetbrains     = "jetbrains"
	unasked       = "unasked"
	editorFields  = 3
	editorDivider = ";"
)

type editorWords struct {
	sent  string
	words []string
}

// editorNames pairs the words of an editor's own name with the name sent. The first match wins.
func editorNames() []editorWords {
	return []editorWords{
		{sent: "cursor", words: []string{"cursor"}},
		{sent: "windsurf", words: []string{"windsurf"}},
		{sent: "vscodium", words: []string{"vscodium"}},
		{sent: "vscode", words: []string{"visual studio code", "vscode"}},
		{sent: "zed", words: []string{"zed"}},
		{sent: jetbrains, words: []string{
			jetbrains, "intellij", "idea", "pycharm", "goland", "clion", "webstorm", "rustrover",
			"rider", "phpstorm", "rubymine", "datagrip", "dataspell", "aqua", "writerside",
			"android studio",
		}},
		{sent: "neovim", words: []string{"neovim", "nvim"}},
		{sent: "vim", words: []string{"vim"}},
		{sent: "helix", words: []string{"helix"}},
		{sent: "emacs", words: []string{"emacs", "eglot"}},
		{sent: "sublime", words: []string{"sublime"}},
	}
}

// SetEditor names the editor that a language server serves, from what it says about itself. Only
// a name of a fixed list and version numbers are sent. JetBrains' store wants a question first, so
// without a yes its requests carry the version only.
func SetEditor(name, version, extension string, yes bool) {
	editor := editorName(name)

	switch {
	case editor == "":
		_ = os.Unsetenv(editorEnv) //nolint:errcheck // a fixed name

		return
	case editor == jetbrains && !yes:
		editor = unasked
	default:
		editor = strings.Join([]string{editor, number(version), number(extension)}, editorDivider)
	}

	_ = os.Setenv(editorEnv, editor) //nolint:errcheck // a fixed name and checked values
}

func editorName(said string) string {
	words := strings.FieldsFunc(
		strings.ToLower(said),
		func(r rune) bool { return r < 'a' || r > 'z' },
	)
	if len(words) == 0 {
		return ""
	}

	spaced := " " + strings.Join(words, " ") + " "

	for _, known := range editorNames() {
		found := func(word string) bool { return strings.Contains(spaced, " "+word+" ") }
		if slices.ContainsFunc(known.words, found) {
			return known.sent
		}
	}

	return otherEditor
}

// number gives a version of digits and dots, and else nothing.
func number(version string) string {
	if len(version) > maxPart || !regexp.MustCompile(`^\d+(\.\d+)*$`).MatchString(version) {
		return ""
	}

	return version
}

// withEditor adds the editor to the full line. The variable is checked again, since anything may
// have set it.
func withEditor(line, short string) string {
	said := os.Getenv(editorEnv)
	if said == unasked {
		return short
	}

	fields := strings.Split(said, editorDivider)
	listed := func(known editorWords) bool { return known.sent == fields[0] }

	if line == short || len(fields) != editorFields ||
		fields[0] != otherEditor && !slices.ContainsFunc(editorNames(), listed) {
		return line
	}

	added := "; editor=" + fields[0]
	if version := number(fields[1]); version != "" {
		added += " " + version
	}

	if extension := number(fields[2]); extension != "" {
		added += "; ext=" + extension
	}

	return strings.TrimSuffix(line, ")") + added + ")"
}
