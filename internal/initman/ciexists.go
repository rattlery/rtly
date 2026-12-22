package initman

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

var pins = regexp.MustCompile(`\bv?\d+\.\d+\.\d+\b|\b[0-9a-f]{40}\b|\b[0-9a-f]{64}\b`)

// The hashes of the files released versions of rtly wrote, with every version and checksum blanked.
//
//nolint:gochecknoglobals // fixed table
var releasedCI = []string{
	"1c3dcf2109dd78e24b648ea2ecf70f5ba0b3205d9371180f0057a0f102c3c349",
	"629973cd32ef9f52b67b1bbb5aed431152516ff9f2cdf2e932822945a6630927",
	"f9c7b627ed091b982b577f7e44fb6b6faa4123596339b38be156b1cfaa4b62cc",
	"a8f1ead363325be8e6975858f2b131f6d237a68f0007dcd2a661c04c83065d47",
	"0e20c5bb0a8ba85cefdac1f07ce0f00e97f02c6b50fd1cc3c5a50c65b0cff6b5",
	"dcfbdbe8f11242eb02e497232933a4d3ae1d7293720227545c8570cd6bdbfba2",
}

func wroteIt(text, fresh string) bool {
	blank := pins.ReplaceAllString(text, "PIN")
	sum := sha256.Sum256([]byte(blank))

	return blank == pins.ReplaceAllString(fresh, "PIN") ||
		slices.Contains(releasedCI, hex.EncodeToString(sum[:]))
}

// jobOf cuts the top-level job that starts with head out of a pipeline file.
func jobOf(text, head string) string {
	start := strings.Index("\n"+text, "\n"+head+"\n")
	if start < 0 {
		return ""
	}

	end := start + len(head) + 1

	for line := range strings.Lines(text[end:]) {
		if line != "\n" && !strings.HasPrefix(line, " ") {
			break
		}

		end += len(line)
	}

	return strings.TrimRight(text[start:end], "\n") + "\n"
}

// existingCI never asks for a file to be removed, since it may hold other jobs.
func existingCI(path, rel, host string, where place, fresh string, mode ciMode) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}

	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	head, _, _ := strings.Cut(fresh, "\n")

	old, job := ourPart(text, host, head, fresh, where)

	switch {
	case old == fresh:
		return fmt.Errorf("%s %w", rel, ErrCIHasJob)
	case old != "" && wroteIt(old, fresh):
		if mode != ciReplace {
			return fmt.Errorf("%s %w", rel, ErrCIOurs)
		}

		return replaceOwn(path, rel, string(raw), old, fresh)
	default:
		return askToAdd(rel, host, job, fresh)
	}
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func ourPart(text, host, head, fresh string, where place) (string, string) {
	if host != hostGitLab {
		return text, ""
	}

	job := jobOf(text, head)
	if where.sub != "" || !wroteIt(text, fresh) {
		return job, job
	}

	return text, job
}

func replaceOwn(path, rel, raw, old, fresh string) error {
	next := strings.Replace(
		strings.ReplaceAll(raw, "\r\n", "\n"),
		strings.TrimRight(old, "\n"),
		strings.TrimRight(fresh, "\n"),
		1,
	)
	if strings.Contains(raw, "\r\n") {
		next = strings.ReplaceAll(next, "\n", "\r\n")
	}

	err := os.WriteFile(path, []byte(next), fileMode) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	return nil
}

func askToAdd(rel, host, job, fresh string) error {
	if host == hostGitHub {
		other := strings.TrimSuffix(rel, ".yml") + "-publish.yml"

		return fmt.Errorf("%s %w %s:"+"\n\n%s", rel, ErrCIAddFile, other, fresh)
	}

	if job != "" {
		fresh = "rattlery-" + fresh
	}

	return fmt.Errorf("%s %w:"+"\n\n%s", rel, ErrCIAddJob, fresh)
}
