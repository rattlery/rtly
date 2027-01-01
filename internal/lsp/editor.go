package lsp

import (
	"encoding/json"

	"github.com/rattlery/rtly/internal/agent"
)

// What is missing or of the wrong type stays empty, since an error would leave the editor without
// a server.
func nameEditor(clientInfo, options json.RawMessage) {
	var client struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}

	var given struct {
		Extension string `json:"extension"`
		Stats     bool   `json:"stats"`
	}

	_ = json.Unmarshal(clientInfo, &client) //nolint:errcheck // see above
	_ = json.Unmarshal(options, &given)     //nolint:errcheck // see above

	agent.SetEditor(client.Name, client.Version, given.Extension, given.Stats)
}

func bringsSnippets(options json.RawMessage) bool {
	var given struct {
		OwnSnippets bool `json:"ownSnippets"`
	}

	return json.Unmarshal(options, &given) == nil && given.OwnSnippets
}
