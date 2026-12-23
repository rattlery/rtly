package main

import (
	"bytes"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pack"
)

// shownDescription closes up the gaps of a description and marks one that stops at the size limit.
func shownDescription(text string) string {
	out := strings.Join(strings.Fields(text), " ")

	last, _ := utf8.DecodeLastRuneInString(out)
	if len(text) >= pack.MaxDescription && (unicode.IsLetter(last) || unicode.IsDigit(last)) {
		out += "..."
	}

	return out
}

type heldWarnings struct {
	text bytes.Buffer
	mu   sync.Mutex
}

func (h *heldWarnings) Write(data []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.text.Write(data) //nolint:wrapcheck // a buffer
}

// warnAfter holds the client's warnings until the call it gives back, so results come first.
func warnAfter(client *fetch.Client) func() {
	out := client.Warnings
	if out == nil {
		return func() {}
	}

	held := &heldWarnings{text: bytes.Buffer{}, mu: sync.Mutex{}}
	client.Warnings = held

	return func() {
		client.Warnings = out
		_, _ = out.Write(held.text.Bytes()) //nolint:errcheck // a warning
	}
}
