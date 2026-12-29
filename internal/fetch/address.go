package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
)

// An address is a host, an account, a repository and a folder.
const addressParts = 4

var hostRE = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// ErrNoAddress is the hub's answer for an address it knows no package at.
//
//nolint:staticcheck // Rattlery is a name
var ErrNoAddress = errors.New("Rattlery knows no package at this address")

// ErrNoLookup is a hub from before folder addresses.
var ErrNoLookup = errors.New("this hub cannot look up folder addresses yet")

// SeveralError is an address that more than one package fits.
type SeveralError struct {
	Address string
	Names   []string
}

func (e *SeveralError) Error() string {
	return fmt.Sprintf("%s fits several packages: %s. Name one of them",
		e.Address, strings.Join(e.Names, ", "))
}

// IsAddress reports whether text can be a folder of a repository, typed in place of a name.
func IsAddress(text string) bool {
	parts := strings.Split(strings.ToLower(text), "/")

	return len(parts) >= addressParts && hostRE.MatchString(parts[0]) &&
		!slices.ContainsFunc(parts, func(part string) bool {
			return part == "" || part == "." || part == ".."
		})
}

// OnGitHub reports an address that cannot be a name, since a GitHub name has three parts.
func OnGitHub(address string) bool {
	return strings.HasPrefix(strings.ToLower(address), lock.ShortHost)
}

type addressAnswer struct {
	Name  string   `json:"name"`
	Names []string `json:"names"`
}

// PackageAt asks the hub which package an address is, and refuses one of another account.
func PackageAt(ctx context.Context, client *http.Client, base, address string) (string, error) {
	query := url.Values{"at": {strings.ToLower(address)}}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		strings.TrimRight(base, "/")+"/v0/address?"+query.Encode(),
		http.NoBody,
	)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", Fail(ErrNetwork, hub.Unreachable(base, err).Error())
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // nothing to do when a read-only body fails to close

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSmall))
	if err != nil {
		return "", Fail(ErrNetwork, hub.Unreachable(base, err).Error())
	}

	if resp.StatusCode == http.StatusNotFound && cannotLookUp(ctx, client, base) {
		return "", fmt.Errorf("%w: %s", ErrNoLookup, address)
	}

	names, err := addressNames(resp, body, address)
	if err != nil {
		return "", err
	}

	for _, name := range names {
		if !fitsAddress(address, name) {
			return "", Fail(ErrVerify, fmt.Sprintf(
				"the hub answered %s with %s, which is not a package of that account, "+
					"so nothing was done", address, strconv.Quote(name)))
		}
	}

	if resp.StatusCode == http.StatusConflict {
		return "", &SeveralError{Address: address, Names: names}
	}

	return names[0], nil
}

// cannotLookUp reads the routes a hub lists at its root, since an unknown route and an unknown
// address both answer 404.
func cannotLookUp(ctx context.Context, client *http.Client, base string) bool {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, strings.TrimRight(base, "/")+"/", http.NoBody,
	)
	if err != nil {
		return false
	}

	resp, err := client.Do(req)
	if err != nil {
		return false
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // nothing to do when a read-only body fails to close

	var root struct {
		Routes []string `json:"routes"`
	}

	err = json.NewDecoder(io.LimitReader(resp.Body, maxSmall)).Decode(&root)

	return err == nil && len(root.Routes) > 0 && !slices.Contains(root.Routes, "GET /v0/address")
}

// addressNames reads the names of a hit, or of an address that several packages fit.
func addressNames(resp *http.Response, body []byte, address string) ([]string, error) {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w: %s", ErrNoAddress, address)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, Fail(ErrNetwork, hub.BusyReply(resp.Header.Get("Retry-After"), body))
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusConflict:
		return nil, Fail(ErrNetwork, hub.ServerReply(resp.StatusCode, body, ""))
	}

	var got addressAnswer

	err := json.Unmarshal(body, &got)
	if resp.StatusCode == http.StatusOK {
		got.Names = []string{got.Name}
	}

	if err != nil || len(got.Names) == 0 {
		return nil, Fail(ErrVerify, "the hub's answer for "+address+" could not be read")
	}

	return got.Names, nil
}

// A broken or hostile hub must not swap in a stranger's package.
func fitsAddress(address, name string) bool {
	owner, _, err := manifest.ParseName(name)

	return err == nil && manifest.HasHost(owner) &&
		strings.HasPrefix(strings.ToLower(address), owner+"/")
}
