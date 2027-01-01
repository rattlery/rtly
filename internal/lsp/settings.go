package lsp

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/rattlery/rtly/internal/config"
)

const wrongType = "rtly: a setting has the wrong type, so its default is used: "

// lintLevel reads what the editor set one lint rule to.
func lintLevel(raw json.RawMessage) (string, bool) {
	var level string

	err := json.Unmarshal(raw, &level)

	return level, err == nil && config.LintLevel(level)
}

// soundSettings are the settings of a right type, and the names of the others.
type soundSettings struct {
	raw   json.RawMessage
	wrong []string
}

// sound leaves out each setting of the wrong type, so that it does not take the others with it.
// It gives false where the settings are no object.
func (s *Server) sound(raw json.RawMessage) (soundSettings, bool) {
	var given map[string]json.RawMessage

	if json.Unmarshal(raw, &given) != nil {
		s.log(logWarning, wrongType+string(raw))

		return soundSettings{raw: nil, wrong: nil}, false
	}

	kept := map[string]json.RawMessage{}

	var wrong []string

	for _, name := range slices.Sorted(maps.Keys(given)) {
		one, err := json.Marshal(map[string]json.RawMessage{name: given[name]})

		var probe Settings

		if err != nil || json.Unmarshal(one, &probe) != nil {
			s.log(logWarning, wrongType+string(one))

			wrong = append(wrong, name)

			continue
		}

		s.badRules(probe.LintRules)

		kept[name] = given[name]
	}

	out, err := json.Marshal(kept)

	return soundSettings{raw: out, wrong: wrong}, err == nil
}

func (s *Server) badRules(rules map[string]json.RawMessage) {
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		if _, known := lintLevel(rules[rule]); !known {
			s.log(
				logWarning,
				"rtly: lint rule "+rule+" takes off, hint or warning, so this is ignored: "+
					string(rules[rule]),
			)
		}
	}
}
