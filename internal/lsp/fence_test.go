package lsp_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

var (
	spans   = regexp.MustCompile("`+")
	escapes = regexp.MustCompile(`\\[[:punct:]]`)
	hosts   = regexp.MustCompile(`(?i)www\.[-_\pL\pN]`)
)

// bare is markdown without its code spans and escaped marks, which is what can link.
func bare(text string) string {
	var out []string

	for text != "" {
		found := spans.FindStringIndex(text)
		for len(found) > 0 && found[0] > 0 && text[found[0]-1] == '\\' {
			out = append(out, text[:found[0]-1], " ")
			text = text[found[0]+1:]
			found = spans.FindStringIndex(text)
		}

		if len(found) == 0 {
			break
		}

		out = append(out, text[:found[0]])
		run := text[found[0]:found[1]]
		rest := text[found[1]:]
		end := closingSpan(rest, len(run))

		if end < 0 {
			out = append(out, run)
			text = rest
		} else {
			out = append(out, " ")
			text = rest[end:]
		}
	}

	return escapes.ReplaceAllString(strings.Join(append(out, text), ""), " ")
}

// closingSpan is where a code span opened with so many backticks ends in rest, or -1.
func closingSpan(rest string, ticks int) int {
	for _, next := range spans.FindAllStringIndex(rest, -1) {
		if next[1]-next[0] == ticks {
			return next[1]
		}
	}

	return -1
}

func links(text string) bool {
	left := bare(text)

	return strings.Contains(left, "](") || strings.Contains(left, "![") ||
		strings.Contains(left, "<") || strings.Contains(left, "://") || hosts.MatchString(left)
}

func unchanged(t *testing.T, text string) {
	t.Helper()

	body, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}

	var after string

	err = json.Unmarshal(lsp.ForWire(body), &after)
	if err != nil || after != text {
		t.Errorf("the writer still changes %q to %q", text, after)
	}
}

func FuzzOutsideText(f *testing.F) {
	f.Add("fn a() /*\n``\U0000200b`\n![x](http://h/) */", "sure", "![i](http://h/) www.h.example")
	f.Add("```\n``\U000e0041``\n", "a`b", "<http://h/> [a](b) wWw.h.example `x")
	f.Add("`\x07``\r\n````", "f", "a@b.example \\` \U0000202e")

	f.Fuzz(func(t *testing.T, declaration, function, said string) {
		if lsp.ForPlain(strings.ReplaceAll(function, "`", "")) == "" {
			return
		}

		line := lsp.ForMarkdown(said)
		unchanged(t, line)

		if links(line) {
			t.Errorf("markdown links: %q", line)
		}

		got := lsp.ForHover(declaration, function, said)
		unchanged(t, got)

		head, rest, _ := strings.Cut(got, "\n\n")
		tail := rest

		if inner := lsp.ForClean(declaration); inner != "" {
			opening, body, _ := strings.Cut(rest, "\n")
			fence := strings.TrimSuffix(opening, lsp.LanguageRattle)
			closing := regexp.MustCompile("(?m)^ {0,3}" + fence + "`*[ \t]*$")
			found := closing.FindStringIndex(body)

			if len(found) == 0 || body[:found[0]] != inner+"\n" {
				t.Fatalf("the fence does not hold the declaration: %q", got)
			}

			tail = body[found[1]:]
		}

		if links(head) || links(tail) {
			t.Errorf("hover links: %q", got)
		}
	})
}
