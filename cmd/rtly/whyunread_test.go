package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/graph"
)

func TestWhyWarnsInTextWhenAPackageCouldNotBeRead(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	deps := env{stdout: &out} //nolint:exhaustruct_v5 // only the writer is read
	got := graph.Graph{
		Nodes: map[string]graph.Node{
			libName: {Name: libName, Version: ver100, Deps: nil, Installed: false},
		},
		Dev: nil, Roots: []string{libName},
	}

	sayWhy(deps, got, libName)
	has(t, out.String(), "Warning: a chain may be missing", "could not be read: "+libName)
}
