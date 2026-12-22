package root_test

import (
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/rootfile"
	"github.com/rattlery/rtly/internal/root"
)

func TestTheBuiltInRootFileCarriesTheBuiltInKey(t *testing.T) {
	t.Parallel()

	key, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	file, err := rootfile.Parse(root.Live(), []hybrid.PublicKey{key})
	if err != nil || file.Origin != logcheck.Origin {
		t.Fatalf("%v %q", err, file.Origin)
	}
}
