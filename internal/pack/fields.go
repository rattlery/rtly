package pack

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
)

type Field struct{ Name, Holds string }

func Fields() []Field {
	return slices.Clone(manifestFields)
}

var manifestFields = []Field{ //nolint:gochecknoglobals // fixed table of the manifest's fields
	{"format", "the number 1"},
	{
		"name",
		"the full source address, such as github.com/acme/widgets, in lower case",
	},
	{"version", "x.y.z, such as 1.2.0"},
	{
		"description",
		"1 to 200 plain characters, no quotes or backslashes. A longer one is cut to fit",
	},
	{
		keywordsKey,
		"optional: up to 5 words of lower-case letters, digits, - and _, such as [\"json\"]",
	},
	{"license", "an SPDX id such as Apache-2.0, or up to 4 ids joined by OR (or by AND)"},
	{"toolchain", "a hash written sha256: followed by 64 hex digits"},
	{
		"cache_key",
		"a hash written sha256: followed by 64 hex digits, worked out from the other fields",
	},
	{"deps", "a list of {name, version, manifest} entries, [] for none: rtly takes them from " +
		"rtly.lock, and each version is the oldest a user may get"},
	{"files", "a list of {role, hash, size} entries with one source entry"},
}

type refusedFlagError struct {
	flag string
	code manifest.Code
}

func (r refusedFlagError) Error() string {
	key := strings.ToLower(string(r.code))

	return fmt.Sprintf("%s is not valid: %q must be %s",
		r.flag, key, strings.TrimPrefix(holds(key), "optional: "))
}

func (r refusedFlagError) Unwrap() error { return r.code }

// RefusedFlag is Refused for a value that a command line flag gave.
func RefusedFlag(flag string, code manifest.Code) error {
	return refusedFlagError{flag: flag, code: code}
}

func holds(name string) string {
	for _, field := range manifestFields {
		if field.Name == name {
			return field.Holds
		}
	}

	return ""
}
