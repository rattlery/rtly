package lsp_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestTheWordBesideACallIsTheJudgedOne(t *testing.T) {
	t.Parallel()

	for disputed, want := range map[string]string{
		``:                 "proved by publisher",
		`"seen to be off"`: "proved by publisher, in doubt",
	} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			hub := newRtHub(t, "")
			dir := hub.project(t)

			if disputed != "" {
				hub.hub.Package = `{"versions":[{"version":"1.0.0","disputed":` + disputed + `}]}`
			}

			var served *lsp.Server

			session := start(t, func(server *lsp.Server) {
				served = server
				server.ServeRattle(t.Context(), hub.client)
			})
			session.initialize(map[string]any{})
			uri := session.view(dir)
			session.read(uri, libUse, "sure(1)")

			// The call to sure stands in the third line.
			got := served.ProofState(t.Context(), uri, lsp.Position{Line: 2, Character: 4})
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
