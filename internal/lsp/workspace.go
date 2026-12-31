package lsp

import (
	"path/filepath"
	"slices"
)

const methodFolders = "workspace/didChangeWorkspaceFolders"

type workspaceFolder struct {
	URI string `json:"uri"`
}

type folderChange struct {
	Added   []workspaceFolder `json:"added"`
	Removed []workspaceFolder `json:"removed"`
}

func (s *Server) changeFolders(change folderChange) {
	var removed []string

	defer func() {
		for _, path := range removed {
			s.tell(methodFolders, path)
		}
	}()

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, folder := range change.Removed {
		if path, ok := PathOf(folder.URI); ok {
			s.folders = slices.DeleteFunc(s.folders, func(one string) bool { return one == path })

			removed = append(removed, path)
		}
	}

	for _, folder := range change.Added {
		if path, ok := PathOf(folder.URI); ok {
			s.folders = append(s.folders, path)
		}
	}
}

// inWorkspace is true of everything when the editor named no folder.
func (s *Server) inWorkspace(uri string) bool {
	path, ok := PathOf(uri)

	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.folders) == 0 || ok && slices.ContainsFunc(s.folders, func(folder string) bool {
		inside, err := filepath.Rel(folder, path)

		return err == nil && filepath.IsLocal(inside)
	})
}
