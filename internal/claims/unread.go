package claims

import (
	"fmt"
	"regexp"
	"strings"

	core "github.com/rattlery/core/claims"
)

var unreadLine = regexp.MustCompile(`BUILD line \d+: .*`)

// Core's refusal carries only its first warning, so an unread root BUILD file can go unnamed.
func withUnread(root string, err error) error {
	if err == nil || !strings.Contains(err.Error(), "there is no rattle_library to claim") ||
		!strings.Contains(err.Error(), "proved = False") {
		return err
	}

	_, rootErr := core.Bazel(root)
	if rootErr == nil {
		return err
	}

	line := unreadLine.FindString(rootErr.Error())
	if line == "" {
		return err
	}

	return fmt.Errorf("%w. The root %s", err, line)
}
