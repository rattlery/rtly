package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestUnbuiltEditorCommandsSaySo(t *testing.T) {
	t.Parallel()

	for args, want := range map[string]string{
		"editor setup": "rtly editor setup is not built yet",
		"check --json": "rtly check --json is not built yet",
		"test --json":  "rtly test --json is not built yet",
	} {
		var said bytes.Buffer

		code := run(context.Background(), strings.Fields(args), strings.NewReader(""), &said, &said)
		if code != exitRefused || !strings.Contains(said.String(), want) {
			t.Error(args, code, said.String())
		}
	}
}
