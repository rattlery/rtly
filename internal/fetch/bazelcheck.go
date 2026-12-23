package fetch

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
)

func (c *Client) registry() string {
	if c.HubURL == hub.DefaultURL {
		return bazel.HubBCR
	}

	return c.HubURL + "/bcr"
}

// SameForBazel stops when the registry would have Bazel accept another archive than the locked one.
func (c *Client) SameForBazel(ctx context.Context, dir string, pkg *lock.Package) error {
	if c.Offline || !bazel.IsProject(dir) {
		return nil
	}

	var source struct {
		Integrity string `json:"integrity"`
	}

	body, err := c.get(ctx,
		c.registry()+"/modules/"+pkg.ModuleName()+"/"+pkg.Version+"/source.json", maxSmall)
	if errors.As(err, new(absent)) {
		return nil // Bazel has nothing to download then
	}

	if err == nil {
		err = json.Unmarshal(body, &source)
	}

	if err != nil {
		c.notef("Warning: could not check what Bazel downloads for %s@%s: %v.",
			pkg.Name, pkg.Version, err)

		return nil
	}

	sum, err := hex.DecodeString(normHex(pkg.SHA256))
	if err != nil {
		return fmt.Errorf("%w: sha256 of %s@%s: %w", ErrVerify, pkg.Name, pkg.Version, err)
	}

	if want := "sha256-" + base64.StdEncoding.EncodeToString(sum); source.Integrity != want {
		return Fail(ErrVerify, fmt.Sprintf(
			"Bazel would download another archive for %s@%s than the logged one: "+
				"the registry's source.json says %q, not %q",
			pkg.Name, pkg.Version, source.Integrity, want,
		))
	}

	return nil
}
