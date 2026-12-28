// Package starlark reads the text of MODULE.bazel and never evaluates it.
package starlark

import (
	"regexp"
	"strings"
)

// A backslash takes the next character into the string, also a line ending.
const quoted = `"(?:[^"\\\n]|\\(?:\r\n|[\s\S]))*"|'(?:[^'\\\n]|\\(?:\r\n|[\s\S]))*'`

// Lexeme finds the comments, strings, words and single marks of Starlark.
var Lexeme = regexp.MustCompile(`#[^\n]*|` +
	`"""(?:\\[\s\S]|[^\\])*?"""|'''(?:\\[\s\S]|[^\\])*?'''|` +
	quoted + `|\w+|[^\s\w#]`)

// CallArgs captures the arguments of a call up to its closing bracket, not one inside a string.
const CallArgs = `((?:` + quoted + `|[^)])*)`

var (
	pathArg = regexp.MustCompile(
		`\bpath\s*=\s*(?:(?:"([^"\n]*)"|'([^'\n]*)')\s*(?:,|$))?`,
	)
	localCall  = regexp.MustCompile(`(?s)\blocal_path_override\s*\(` + CallArgs + `\)`)
	moduleName = regexp.MustCompile(`\bmodule_name\s*=\s*["']([^"']*)["']`)

	depCall = regexp.MustCompile(`(?s)\bbazel_dep\s*\(([^)]*)\)`)
	nameArg = regexp.MustCompile(`\bname\s*=\s*["']([^"']*)["']`)
	devArg  = regexp.MustCompile(`\bdev_dependency\s*=\s*True\b`)
)

// DevModules names the modules whose bazel_dep is for development only.
func DevModules(text string) map[string]bool {
	out := map[string]bool{}

	for _, call := range depCall.FindAllStringSubmatch(Uncommented(text), -1) {
		if name := nameArg.FindStringSubmatch(call[1]); name != nil && devArg.MatchString(call[1]) {
			out[name[1]] = true
		}
	}

	return out
}

// LocalFolders has the folder of each module that a local_path_override names.
func LocalFolders(text string) map[string]string {
	out := map[string]string{}

	for _, call := range localCall.FindAllStringSubmatch(Uncommented(text), -1) {
		name := moduleName.FindStringSubmatch(call[1])
		folder, found := Path(call[1])

		if name != nil && found {
			out[name[1]] = folder
		}
	}

	return out
}

// Path has the path argument of a call. It is empty when it is not one plain string.
func Path(args string) (string, bool) {
	path := pathArg.FindStringSubmatch(args)
	if path == nil {
		return "", false
	}

	return path[1] + path[2], true
}

// Uncommented blanks every comment and keeps each byte where it was.
func Uncommented(text string) string {
	out := []byte(text)

	var quote byte

	comment := false

	for pos := 0; pos < len(out); pos++ {
		switch char := out[pos]; {
		case char == '\n':
			comment, quote = false, 0
		case comment:
			out[pos] = ' '
		case quote != 0 && strings.HasPrefix(text[pos:], "\\\r\n"):
			pos += len("\r\n")
		case quote != 0:
			quote, pos = inString(char, quote, pos)
		case strings.IndexByte(`"'`, char) >= 0:
			quote = char
		case char == '#':
			comment = true
			out[pos] = ' '
		default:
		}
	}

	return string(out)
}

//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func inString(char, quote byte, pos int) (byte, int) {
	if char == '\\' {
		return quote, pos + 1
	}

	if char == quote {
		return 0, pos
	}

	return quote, pos
}
