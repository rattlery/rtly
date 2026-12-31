package lsp

import (
	"path/filepath"
	"testing"
)

func TestAClosedFolderDropsItsReadings(t *testing.T) {
	t.Parallel()

	var none Child

	server := New("dev", none, func(dir string) string { return dir })
	ServeToml(server, nil)
	server.ServeFeatures()
	server.wire()

	closed, kept := t.TempDir(), t.TempDir()
	folders := []workspaceFolder{{URI: fileURI(closed)}, {URI: fileURI(kept)}}
	server.changeFolders(folderChange{Added: folders, Removed: nil})
	server.project(filepath.Join(closed, "a.rt"))
	server.project(filepath.Join(kept, "a.rt"))
	server.toml.known(closed)
	server.toml.calls.project(closed)

	server.changeFolders(folderChange{Added: nil, Removed: folders[:1]})
	server.work.Wait()

	server.shared.mu.Lock()
	defer server.shared.mu.Unlock()

	if len(server.shared.projects) != 1 || server.shared.projects[kept] == nil {
		t.Error("projects:", server.shared.projects)
	}

	if len(server.toml.projects) != 0 || len(server.toml.calls.projects) != 0 {
		t.Error("kept of a closed folder:", server.toml.projects, server.toml.calls.projects)
	}
}
