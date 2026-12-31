package lsp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompletingAPackageFunctionShowsItsContractAndFirstDocLines(t *testing.T) {
	t.Parallel()

	project := typingProject(t)
	source := "/// Writes a byte as hex.\n/// ![x](https://example.com/x.png)\n/// third\n/// fourth\n" +
		"pub fn encode_hex(byte: u32) -> u32\n    ensures { result ≤ 255 }\n{\n    byte\n}\n"

	err := os.WriteFile(filepath.Join(project.dir, ".rtly", "pkgs", "github.com", "rattlery", "hex",
		libVersion, "src", "lib.rt"), []byte(source), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	project.loaded()

	items := project.items(libName, project.typed(libName, "fn f() {\n    encode_h▮"))

	raw, err := json.Marshal(items[0]["documentation"])
	if err != nil {
		t.Fatal(err)
	}

	got := string(raw)
	for _, want := range []string{
		"markdown", "Writes a byte as hex.", "third", "Ensures: ` result ≤ 255 `",
		"`![x](https://example.com/x.png`)",
	} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}

	if strings.Contains(got, "fourth") {
		t.Error(got)
	}
}
