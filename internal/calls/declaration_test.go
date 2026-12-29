package calls_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/calls"
)

func TestDeclarationAsThePackageWritesIt(t *testing.T) {
	t.Parallel()

	lib := calls.Package{Name: "acme/sized", Version: release, Files: tree(map[string]string{
		buildFile: libBuild,
		"lib.rt": "pub struct Table;\r\nimpl Table {\r\n    /// Not part of it.\r\n    #[total]\r\n" +
			"    pub(crate) const fn size(n: u32) -> u32\r\n        requires { n < 9 }\r\n    {\r\n" +
			"        n\r\n    }\r\n}\r\npub unsafe extern \"C\" fn raw(a: [u8; 2]) ensures { ⊤ } {}\r\n",
	})}
	found := scan(t, map[string]string{
		mainFile: "fn main() {\n    acme_lib::Table::size(1);\n    acme_lib::raw([0, 0]);\n}\n",
	}, lib)
	want := map[string]string{
		"acme_lib::Table::size": "#[total]\npub(crate) const fn size(n: u32) -> u32\n    requires { n < 9 }",
		"acme_lib::raw":         "pub unsafe extern \"C\" fn raw(a: [u8; 2]) ensures { ⊤ }",
	}

	for _, used := range found.Used {
		for _, item := range used.Functions {
			if item.Declaration != want[item.Name] {
				t.Errorf("%s: %q", item.Name, item.Declaration)
			}

			delete(want, item.Name)
		}
	}

	if len(want) > 0 {
		t.Errorf("not called: %v of %v", want, listed(&found))
	}
}
