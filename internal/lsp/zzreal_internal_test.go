package lsp

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

//nolint:paralleltest // it runs the real checker, once
func TestRealPlanting(t *testing.T) {
	program, root := os.Getenv("REAL_RTLY"), os.Getenv("REAL_PROJECT")
	if program == "" {
		t.Skip("runs in the temporary workflow only")
	}

	server := New(
		"dev",
		Child{Program: program, env: nil, leave: nil, grace: 0},
		func(string) string { return root },
	)
	server.out = &bytes.Buffer{}
	registerRecord(server)
	server.keeps.can = func(string) Can {
		return Can{Trusted: true, Linux: true, Toolchain: true, Offline: false}
	}
	uri := fileURI(filepath.Join(root, "src", "lib.rt"))

	for _, function := range []string{"low", "next", "low_half"} {
		said, err := server.keeps.plant(
			t.Context(),
			commandFor(t, about(uri, "src/lib.rt::"+function)),
		)
		t.Logf("%s: %+v %v", function, said, err)
	}
}
