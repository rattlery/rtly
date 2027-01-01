package initman

import (
	"os"
	"path"
	"path/filepath"

	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
)

// Listing lists dir less the packed bundle in out, and says what that takes.
//
//nolint:gocritic // the two results are plain from the line above
func Listing(dir, out string) (*pack.Listing, string) {
	return pack.NewListing(dir).Without(out, func(name string) bool {
		return IsBundleFile(dir, name)
	})
}

// IsBundleFile reports whether the file name, under root, is what rtly pack or rtly sign wrote.
func IsBundleFile(root, name string) bool {
	switch base := path.Base(name); {
	case base == ArchiveFile || base == ClaimsFile:
		return true
	case path.Ext(base) != ".sig":
		return false
	}

	for _, beside := range []string{ArchiveFile, ClaimsFile} {
		info, err := os.Stat(
			filepath.Join(root, filepath.FromSlash(path.Join(path.Dir(name), beside))),
		)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}

	return ownerkey.IsSignatureFile(filepath.Join(root, filepath.FromSlash(name)))
}
