// Package skills holds the rtly skill, as the Claude plugin ships it.
package skills

import "embed"

// Files is the folder rtly.
//
//go:embed rtly
var Files embed.FS
