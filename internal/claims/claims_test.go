package claims_test

import (
	"errors"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const sample = `{"verdict":"accepted:with-axioms","axioms":["low.Base.given"],` +
	`"trust":{"clean":false,"assumed":["low.Base.given"]},"holes":{"declarations":1},` +
	`"declarations":[{"name":"uses","status":"admitted","assumed":false},` +
	`{"name":"given","status":"axiom"},{"name":"bad","status":"rejected"},` +
	`{"name":"ok","status":"accepted"}],` +
	`"modules":[{"name":"low.Base","verdict":"accepted","rests_on":null},` +
	`{"name":"low.Top","verdict":"rejected"}],` +
	`"antt":"0.9.1","kernel_build":"k42","extra":{"ignored":true}}`

func TestConvert(t *testing.T) {
	t.Parallel()

	out, err := claims.Convert([]byte(sample), "sha256:ab")
	if err != nil {
		t.Fatal(err)
	}

	want := `{"rattlec":"0.9.1 kernel k42","compiler_hash":"sha256:ab","properties":[` +
		`{"name":"uses","status":"proved"},{"name":"given","status":"assumed"},` +
		`{"name":"bad","status":"failed"},{"name":"ok","status":"proved"}],` +
		`"unproved_modules":["low.Top"],"axioms":1,"holes":1,"contract_share":0.5}`
	if string(out) != want {
		t.Errorf("out = %s", out)
	}
}

func TestConvertNoAxioms(t *testing.T) {
	t.Parallel()

	out, err := claims.Convert([]byte(`{"antt":"1","holes":{"declarations":0}}`), "sha256:ab")
	if err != nil {
		t.Fatal(err)
	}

	want := `{"rattlec":"1","compiler_hash":"sha256:ab","properties":[],` +
		`"unproved_modules":[],"axioms":0,"holes":0,"contract_share":0}`
	if string(out) != want {
		t.Errorf("out = %s", out)
	}
}

func TestConvertBad(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{`{}`, `nope`} {
		_, err := claims.Convert([]byte(bad), "sha256:ab")
		if !errors.Is(err, claims.ErrBad) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}
