package ide_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

func TestAFunctionHasTheCompilersName(t *testing.T) {
	t.Parallel()

	file := ide.Read("src/lib.rt", "pub fn root(x: u32) -> u32 { x }\n"+
		"pub mod deep {\n    pub fn inner(x: u32) -> u32 { x }\n}\n"+
		"pub struct Cap;\n"+
		"impl Cap {\n    pub fn held(x: u32) -> u32 { x }\n}\n"+
		"impl<T: Copy> Holder<T> {\n    fn get(&self) -> T { self.0 }\n}\n"+
		"impl<T> core::fmt::Show<T> for Cap {\n    fn shown(&self) {}\n}\n")

	var got []string

	for index := range file.Items {
		if item := &file.Items[index]; item.Kind == ide.Func {
			got = append(got, file.CompilerName(item))
		}
	}

	want := []string{
		"root",
		"deep-inner",
		"impl-Cap-held",
		"impl-Holder-get",
		"impl-Show-for-Cap-shown",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
