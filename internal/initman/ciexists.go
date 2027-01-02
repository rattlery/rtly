package initman

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/mod/semver"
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

var (
	rtlyVersion = regexp.MustCompile(`(?:version: |releases/download/|publish-)v(\d+\.\d+\.\d+)`)
	actionPin   = regexp.MustCompile(`rattlery/action@[0-9a-f]{40} # v\d+\.\d+\.\d+`)
)

const (
	newestListed = "0.25.0"
	// The hub serves the templates up to this release with the old tag check, byte for byte.
	lastOldCheck = "0.15.0"
	lastShortTag = "0.18.0"
	// rtly 0.10.0 writes this pin beside the version of the newest release.
	latestWriter = "5e2135b595effd25b7af56672db7ff50c8c527c5 # v0.3.0"
	action050    = "506d1fa6f26ee0c3b824c761102a1f435aff18ff # v0.5.0"
	action060    = "c271bad099cff298eb0a15123a318bfd8d33e434 # v0.6.0"
	action070    = "7bda3c7632e080e2d65916456ef8fa1ce2b94e5e # v0.7.0"
	action080    = "8c77586e7875078dbabec441a6bf433c41f53825 # v0.8.0"
	action090    = "63f9f522e5c8bf28cca7c16847eccd27463b446d # v0.9.0"
	action091    = "9c8f37fbd20afb65ebc871b880e286ccfab48fd6 # v0.9.1"
	action0100   = "39d8b29c5ab4f343a8a4f46b0abbf3098095cd71 # v0.10.0"
	action0102   = "b71e0b16e61c4781481e80cbc30384a0357dee67 # v0.10.2"
)

// The action pin each release of rtly wrote, by the rtly version written beside it.
//
//nolint:gochecknoglobals // fixed table
var releasedActions = map[string][]string{
	"0.4.1": {
		"92dbd4c1f3eafdaebeb1967affc4e971800e76c7 # v0.1.6",
		"3c0ea95a275ef5f8256bbc9ca3583b7e6a271b83 # v0.2.0",
		"12b031c77f68ba4981cf6b90f1a423473e844908 # v0.2.1",
		"e01534c26fb705df985b062d651a2da6fdde45ff # v0.2.2",
	},
	"0.10.0":     {latestWriter},
	"0.11.0":     {latestWriter, "ffa9571a0763aef2eba47808ecddcc0aeacfbfb2 # v0.4.0"},
	"0.12.0":     {latestWriter, "ffa9571a0763aef2eba47808ecddcc0aeacfbfb2 # v0.4.0"},
	"0.13.0":     {latestWriter, "d7540e2e4995c2899967c2eb1f12ae3d419799d5 # v0.4.1"},
	"0.13.1":     {latestWriter, "a4d0bd0eaafd2812792021f276a031a72a882453 # v0.4.2"},
	"0.14.0":     {latestWriter, "ac5c46026f68b8ac2fb36c6725037e2a7db3770e # v0.4.3"},
	"0.15.0":     {latestWriter, action050},
	"0.16.0":     {latestWriter, action050},
	"0.17.0":     {latestWriter, action050},
	"0.18.0":     {latestWriter, action060},
	"0.19.0":     {latestWriter, action060},
	"0.20.0":     {latestWriter, action070},
	"0.20.1":     {latestWriter, action080},
	"0.21.0":     {latestWriter, action090},
	"0.22.0":     {latestWriter, action091},
	"0.23.0":     {latestWriter, action0100},
	"0.24.0":     {latestWriter, action0100},
	newestListed: {latestWriter, action0102},
}

func versionOf(text string) string {
	found := rtlyVersion.FindStringSubmatch(text)
	if found == nil {
		return ""
	}

	return found[1]
}

func newer(version, than string) bool {
	return semver.Compare("v"+version, "v"+than) > 0
}

// releasedPins reports whether every pin in text is one that a release of rtly wrote there.
func releasedPins(text, fresh string) bool {
	version := versionOf(text)
	mine, current := actionPin.FindString(text), actionPin.FindString(fresh)

	if mine != "" {
		allowed, listed := releasedActions[version]
		if !listed && newer(version, newestListed) {
			allowed = []string{latestWriter, strings.TrimPrefix(current, "rattlery/action@")}
		}

		if !slices.Contains(allowed, strings.TrimPrefix(mine, "rattlery/action@")) {
			return false
		}

		text = strings.Replace(text, mine, current, 1)
	}

	have := pins.FindAllString(rtlyVersion.ReplaceAllString(text, ""), -1)
	want := pins.FindAllString(rtlyVersion.ReplaceAllString(fresh, ""), -1)

	// The first workflows ran no action, so they hold only the first of today's pins.
	if mine == "" {
		want = want[:min(len(have), len(want))]
	}

	return slices.Equal(have, want)
}

// mayReplace gives why a part rtly wrote must stay as it is, or nil.
func mayReplace(rel, old, fresh string, mode ciMode) error {
	switch {
	case mode == ciKeep && newer(versionOf(old), versionOf(fresh)):
		return fmt.Errorf("%s %w", rel, ErrCINewer)
	case mode == ciKeep && strings.Contains(old, gitlabBase):
		return nil
	case mode == ciKeep && !releasedPins(old, fresh):
		return fmt.Errorf("%s %w", rel, ErrCIOurs)
	default:
		return nil
	}
}

func wroteIt(text, fresh string) bool {
	blank := pins.ReplaceAllString(text, "PIN")
	sum := sha256.Sum256([]byte(blank))
	before := withoutFreeDisk(fresh)

	return blank == pins.ReplaceAllString(fresh, "PIN") ||
		blank == pins.ReplaceAllString(before, "PIN") ||
		blank == pins.ReplaceAllString(withShortTag(before), "PIN") ||
		blank == pins.ReplaceAllString(withOldCheck(before), "PIN") ||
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
func existingCI(path, rel, fresh string, mode ciMode) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}

	text := strings.ReplaceAll(string(raw), "\r\n", "\n")

	switch {
	case text == fresh:
		return fmt.Errorf("%s %w", rel, ErrCIHasJob)
	case wroteIt(text, fresh):
		err = mayReplace(rel, text, fresh, mode)
		if err != nil {
			return err
		}

		return replaceOwn(path, rel, string(raw), text, fresh)
	default:
		other := strings.TrimSuffix(rel, ".yml") + "-publish.yml"

		return fmt.Errorf("%s %w %s:"+"\n\n%s", rel, ErrCIAddFile, other, fresh)
	}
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

	err := swap.File(path, []byte(next), fileMode)
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	return nil
}
