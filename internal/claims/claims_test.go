package claims_test

import (
	"errors"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestCheck(t *testing.T) {
	t.Parallel()

	out, err := claims.Check(
		[]byte(
			`{"rattlec":"0.14.2","compiler_hash":"sha256:ab","axioms":0,"holes":0,"contract_share":0.5}`,
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	want := `{"rattlec":"0.14.2","compiler_hash":"sha256:ab","properties":[],` +
		`"unproved_modules":[],"axioms":0,"holes":0,"contract_share":0.5}`
	if string(out) != want {
		t.Errorf("out = %s", out)
	}

	for _, bad := range []string{`{}`, `nope`, `{"rattlec":"1","contract_share":2}`} {
		_, err = claims.Check([]byte(bad))
		if !errors.Is(err, claims.ErrBad) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}
