package record

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
)

// Digest names a set of files by their names and texts.
func Digest(sets ...map[string]string) string {
	sum := sha256.New()

	for _, files := range sets {
		for _, name := range slices.Sorted(maps.Keys(files)) {
			text := sha256.Sum256([]byte(files[name]))
			_, _ = sum.Write(append([]byte(name+"\x00"), text[:]...))
		}

		_, _ = sum.Write([]byte{0})
	}

	return hex.EncodeToString(sum.Sum(nil))
}
