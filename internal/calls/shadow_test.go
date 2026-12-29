package calls_test

import "testing"

func TestNamesThatHideAFunctionAreNoUses(t *testing.T) {
	t.Parallel()

	for name, code := range map[string]string{
		"match arm": "fn main() { match x { Some(sure) => sure(7), None => 0 }; }",
		"arm block": "fn main() { match x { (1, sure) if true => { sure(7) } } }",
		"const":     "fn main() { sure(7); const sure: fn(u32) = other; }",
		"static":    "fn main() { static mut sure: fn(u32) = other; sure(7); }",
		"generic":   "fn main<sure>(x: u32) { sure(7); }",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			project := map[string]string{
				mainFile:  "use acme_lib::sure;\n" + code,
				buildFile: "rattle_binary(name = \"app\")\n",
			}

			found := scan(t, project, library())
			if len(found.Uses) != 0 || found.Lost == 0 {
				t.Errorf("uses: %v, lost: %d", found.Uses, found.Lost)
			}
		})
	}
}
