package lsp

import (
	"encoding/json"
	"path/filepath"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pkgdir"
)

// trust takes what the client says of the folders at start.
func (s *Server) trust(raw json.RawMessage) {
	var given Settings

	err := json.Unmarshal(raw, &given)
	trusted := err == nil && given.Trusted != nil && *given.Trusted

	s.mu.Lock()
	defer s.mu.Unlock()

	s.trusted = trusted
	if !trusted {
		s.Child.env = fetch.OwnMirrorEnv()
	}
}

// guarded asks for a client without a project's folder unless that project is trusted, so that no
// file of it names a host.
func (s *Server) guarded(connect Connect) Connect {
	return func(dir string) (*fetch.Client, error) {
		s.mu.Lock()
		trusted := s.trusted
		s.mu.Unlock()

		// The vendored archives are the project's own, not those of where the server runs.
		vendor := ""
		if pkgdir.Strange(dir) == "" {
			vendor = filepath.Join(dir, fetch.VendorPath)
		}

		if !trusted || pkgdir.Strange(dir, "rtly.toml") != "" {
			dir = ""
		}

		client, err := connect(dir)
		if err == nil {
			client.VendorDir = vendor
		}

		return client, err
	}
}
