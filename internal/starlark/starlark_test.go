package starlark_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/starlark"
)

func TestLexemeEndsStringsWhereStarlarkDoes(t *testing.T) {
	t.Parallel()

	for name, text := range map[string]string{
		"continued":           "x = \"\\\n\"; hidden()",
		"continued, CRLF":     "x = \"\\\r\n\"; hidden()",
		"continued, single":   "x = 'a\\\nb'; hidden()",
		"raw, continued":      "x = r\"\\\n\"; hidden()",
		"raw, quote":          `x = r"\""; hidden()`,
		"escaped backslash":   `x = "\\"; hidden()`,
		"triple":              "x = \"\"\"\n\"\"\"; hidden()",
		"triple, quote":       `x = """\""""; hidden()`,
		"triple, backslashes": `x = """\\"""; hidden()`,
	} {
		if !slices.Contains(starlark.Lexeme.FindAllString(text, -1), "hidden") {
			t.Error(name, starlark.Lexeme.FindAllString(text, -1))
		}
	}

	for name, text := range map[string]string{
		"one string":        "x = \"\\\nhidden\"",
		"one triple string": `x = """\""" hidden"""`,
	} {
		if slices.Contains(starlark.Lexeme.FindAllString(text, -1), "hidden") {
			t.Error(name, starlark.Lexeme.FindAllString(text, -1))
		}
	}
}

func TestAnEscapedBackslashDoesNotContinueAString(t *testing.T) {
	t.Parallel()

	if got := starlark.Lexeme.FindAllString("x = \"\\\\\n", -1); got[2] != "\"" {
		t.Error(got)
	}
}

func TestUncommentedFollowsAStringOverItsLineEnd(t *testing.T) {
	t.Parallel()

	for _, end := range []string{"\n", "\r\n"} {
		text := "x = \"\\" + end + "# kept\""
		if got := starlark.Uncommented(text); got != text {
			t.Errorf("%q", got)
		}
	}

	if got := starlark.Uncommented("x = \"\\\\\" #c"); got != "x = \"\\\\\"   " {
		t.Errorf("%q", got)
	}
}

func TestDevModulesTakesSpaceBeforeTheBracket(t *testing.T) {
	t.Parallel()

	got := starlark.DevModules(
		"bazel_dep (name = \"a\", dev_dependency = True)\n" +
			"bazel_dep\n(name = \"b\", dev_dependency = True)\n" +
			"my_bazel_dep (name = \"c\", dev_dependency = True)\n",
	)
	if !got["a"] || !got["b"] || got["c"] {
		t.Fatal(got)
	}
}
