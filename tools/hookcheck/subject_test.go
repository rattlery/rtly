package main

import (
	"strings"
	"testing"
)

const (
	styleConv  = "conventional"
	stylePlain = "plain"
)

func TestCheckSubject(t *testing.T) {
	t.Parallel()

	long := "feat: " + strings.Repeat("a", maxSubject)

	tests := []struct {
		name    string
		style   string
		message string
		ok      bool
	}{
		{"conventional plain", styleConv, "feat: add thing\n", true},
		{"conventional scope", styleConv, "fix(save): keep the slot\n", true},
		{"conventional breaking", styleConv, "refactor(api)!: drop v1\n", true},
		{"conventional with body", styleConv, "docs: add page\n\nWhy.\n", true},
		{"conventional comments ignored", styleConv, "ci: add job\n# Please enter\n", true},
		{"conventional merge", styleConv, "Merge branch 'x'\n", true},
		{"conventional revert", styleConv, "Revert \"feat: add thing\"\n", true},
		{"conventional no type", styleConv, "add thing\n", false},
		{"conventional bad type", styleConv, "feature: add thing\n", false},
		{"conventional upper description", styleConv, "feat: Add thing\n", false},
		{"conventional no space", styleConv, "feat:add thing\n", false},
		{"conventional full stop", styleConv, "feat: add thing.\n", false},
		{"conventional too long", styleConv, long + "\n", false},
		{"conventional no blank line", styleConv, "feat: add thing\nbody\n", false},
		{"conventional empty", styleConv, "\n", false},
		{"plain ok", stylePlain, "Add thing\n", true},
		{"plain lower", stylePlain, "add thing\n", false},
		{"plain full stop", stylePlain, "Add thing.\n", false},
		{"plain too long", stylePlain, "A" + strings.Repeat("a", maxSubject) + "\n", false},
		{"plain merge", stylePlain, "Merge pull request #1\n", true},
		{"unknown style", "other", "Add thing\n", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := checkSubject(test.message, test.style)
			if (err == nil) != test.ok {
				t.Errorf(
					"checkSubject(%q, %q) error = %v, want ok = %v",
					test.message,
					test.style,
					err,
					test.ok,
				)
			}
		})
	}
}
