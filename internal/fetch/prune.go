package fetch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/lock"
)

// PruneVendor removes the vendored archives no row of keep names, and says how many.
func PruneVendor(dir string, keep []lock.Package) (int, error) {
	folder := filepath.Join(dir, VendorPath)

	found, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("read %s: %w", VendorPath, err)
	}

	wanted := map[string]bool{}
	for _, pkg := range keep {
		wanted[normHex(pkg.SHA256)] = true
	}

	gone := 0

	for _, entry := range found {
		if !hexRE.MatchString(entry.Name()) || wanted[entry.Name()] {
			continue
		}

		err = os.Remove(filepath.Join(folder, entry.Name()))
		if err != nil {
			return gone, fmt.Errorf("remove from %s: %w", VendorPath, err)
		}

		gone++
	}

	return gone, nil
}
