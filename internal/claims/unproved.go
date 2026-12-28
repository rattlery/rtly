package claims

import (
	"errors"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	// Core exports no error for this refusal, so its words are all there is to tell it by.
	everyLibraryUnproved = "sets proved = False, so nothing is proved"
	goesOutUnproved      = "the author set proved = False on every library that can be claimed, " +
		"so the package goes out without any proved claim"
)

// onlyUnproved tells a refusal where proved = False is all that keeps a library from a claim.
func onlyUnproved(warnings []string, err error) bool {
	return errors.Is(err, core.ErrRefused) &&
		strings.Contains(err.Error(), everyLibraryUnproved) &&
		!slices.ContainsFunc(warnings, func(warning string) bool {
			return !strings.Contains(warning, "sets proved = False and is not claimed") &&
				!strings.Contains(warning, "is not claimed, as it shares the sources of")
		})
}
