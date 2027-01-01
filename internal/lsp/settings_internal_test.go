package lsp

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
)

func TestABadFieldDoesNotTakeTheOthersOfItsSettingWithIt(t *testing.T) {
	t.Setenv(agent.OfflineEnv, "")

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	server := New("dev", child, func(dir string) string { return dir })
	server.settings(json.RawMessage(`{"check":{"on":"off","timeout":"5","threads":2}}`))

	got := server.Chosen().Check
	if got == nil || got.On != "off" || got.Timeout != 0 || got.Threads != 2 {
		t.Errorf("%+v", got)
	}
}

func TestABadSettingDoesNotTakeItsNeighboursWithIt(t *testing.T) {
	t.Setenv(agent.OfflineEnv, "")

	for _, bad := range []string{
		`"lintRules":{"axiom":false,"open_proof":"off"}`,
		`"lintRules":{"open_proof":"off"},"hints":"yes"`,
		`"lintRules":{"open_proof":"off"},"check":{"timeout":"5"}`,
		`"lintRules":{"open_proof":"off"},"others":[1]`,
	} {
		t.Setenv(agent.OfflineEnv, "")

		child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
		server := New("dev", child, func(dir string) string { return dir })
		server.settings(
			json.RawMessage(`{"offline":true,"lint":false,"language":"off",` + bad + `}`),
		)

		chosen := server.Chosen()
		rules := (&linter{server: server}).levels("") //nolint:exhaustruct_v5 // only reads

		if os.Getenv(agent.OfflineEnv) != "1" || chosen.Lint == nil || *chosen.Lint ||
			chosen.Language != languageOff || len(rules) != 1 || rules["open_proof"] != "off" {
			t.Errorf("%s: offline %q, %+v, %v", bad, os.Getenv(agent.OfflineEnv), chosen, rules)
		}
	}
}
