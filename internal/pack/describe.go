package pack

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/manifest"
)

const (
	MaxDescription = 200
	ellipsis       = "..."
	// CutNote is the one line said when a description did not fit.
	CutNote = "the description is over 200 bytes, so it was cut to fit"
)

// Fit cuts at the last full sentence that fits, or else at a word, and says if it was a word.
func Fit(text string) (string, bool) {
	if len(text) <= MaxDescription {
		return text, false
	}

	for end := MaxDescription; end > 0; end-- {
		if text[end] == ' ' && strings.ContainsRune(".!?", rune(text[end-1])) {
			return text[:end], false
		}
	}

	room := MaxDescription - len(ellipsis)

	end := strings.LastIndexByte(text[:room+1], ' ')
	if end <= 0 {
		end = room
	}

	return text[:end] + ellipsis, true
}

// Parse reads a manifest in any layout and cuts a long description, which the cache key
// does not cover.
func Parse(raw []byte) (manifest.Manifest, manifest.Code) {
	raw = canonical(raw)

	long := described(raw)
	if len(long) > MaxDescription {
		short, _ := Fit(long)
		raw = bytes.Replace(raw, []byte(`"`+long+`"`), []byte(`"`+short+`"`), 1)
	}

	return manifest.Parse(raw)
}

func described(raw []byte) string {
	var head struct {
		Description string `json:"description"`
	}

	err := json.Unmarshal(raw, &head)
	if err != nil {
		return ""
	}

	return head.Description
}

func cutNotes(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile)) //nolint:gosec // the project
	if err != nil || len(described(raw)) <= MaxDescription {
		return nil
	}

	return []string{CutNote}
}
