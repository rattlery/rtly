package claims_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
)

func weakOf(t *testing.T, source string) []string {
	t.Helper()

	dir := tree(t, map[string]string{"src/lib.rt": source})

	return claims.Weak(dir, core.SourceProperties(dir, "low", nil, nil))
}

func TestWeakNamesAnEnsuresThatSaysNothing(t *testing.T) {
	t.Parallel()

	const silent = "low::f is proved, but no ensures mentions the result or a changed argument"

	for source, want := range map[string]string{
		"fn f(n: u64) -> u64 ensures { n <= 10 } { n }":           silent,
		"fn f(n: u64) -> u64 ensures { old(result) ≡ n } { n }":   silent,
		"fn f(v: &mut V) ensures { length v.old ≤ 10 } {}":        silent,
		"fn f(n: u64) -> u64 ensures { true } { n }":              "always true (true)",
		"fn f(n: u64) -> u64 ensures { n == n } { n }":            "always true (n == n)",
		"fn f(n: u64) -> u64 ensures { (result ≡ result) } { n }": "always true",
	} {
		got := weakOf(t, source)
		if len(got) != 1 || !strings.Contains(got[0], "low::f") || !strings.Contains(got[0], want) {
			t.Errorf("%s: got %q", source, got)
		}
	}
}

func TestWeakLeavesRealContractsAlone(t *testing.T) {
	t.Parallel()

	for _, source := range []string{
		"fn f(n: u64) -> u64 ensures { n <= result } { n }",
		"fn f(out: &mut [u8]) ensures { length out.new ≡ length out.old } {}",
		"fn f<'a>(out: &'a mut V, n: u64) ensures { specs.sorted out } {}",
		"fn f(&mut self) ensures { self.new.state ≡ self.old.state } {}",
		"fn f(w: Writer) ensures { w.new ≡ w.old } {}",
		"fn f(n: u64) ensures { n <= 10 } {}",
		"fn f(n: u64) -> () ensures { n <= 10 } {}",
		"fn f(n: u64) -> ! ensures { n <= 10 } { loop {} }",
		"fn f(n: u64) -> (r: u64) ensures { r ≡ n } { n }",
		"fn f(n: u64) -> u64 ensures { ⊥ } { n }",
		"fn f(n: u64) -> u64 ensures a { n <= 10 } ensures b { result ≡ n } { n }",
		"fn f(a: bool, b: bool) -> bool ensures { a || result == a || result } { a }",
		"fn f(n: u64) -> u64 ensures { n <= 10 } ensures* { specs.lent result } { n }",
		"struct A; impl A { fn f(&self) ensures { self.now ≡ 1 } {} }",
		"#[total]\nfn f(n: u64) -> u64 { n }",
		"fn f<F: Fn(u64) -> u64, G: Fn(u64) -> u64>(g: F, h: G, v: &mut V) ensures { sorted v } {}",
		"fn f(n: u64) -> u64 ensures small { n <= 10 } ensures value { result ≡ " +
			strings.Repeat("specs.very_long_name n + ", 90) + "0 } { n }",
		"fn f(x: f64) -> f64 ensures { x == x } ensures value { result ≡ x } { x }",
		"fn f(x: f64) -> f64 ensures { x == x } { x }",
		"fn div(a: u64, b: u64) -> u64 ensures nonzero { ¬ (b ≡ 0) } { a / b }",
		"fn at(v: &[u8], i: u64) -> u8 ensures { i < length v } { v[i] }",
		"fn f(n: u64) -> (u64, u64) ensures { result.0 ≡ n } { (n, n) }",
		"fn set(&self, v: u64) -> bool ensures { self.now.value ≡ v } { true }",
		"fn f(n: u64) -> u64 ensures a { result ≡ n } ensures b { ⊤ } { n }",
		"fn f(n: u64) -> u64 panics_only_if { n ≡ 0 } ensures { n ≤ 10 } { n }",
	} {
		if got := weakOf(t, source); len(got) != 0 {
			t.Errorf("%s: got %q", source, got)
		}
	}
}

func TestWeakStopsAfterFiveLines(t *testing.T) {
	t.Parallel()

	var source strings.Builder
	for i := range 8 {
		_, _ = source.WriteString("fn f" + strconv.Itoa(i) + "() -> u64 ensures { true } { 1 }\n")
	}

	got := weakOf(t, source.String())
	if len(got) != 6 || !slices.Contains(got, "and 3 more proved functions like these") {
		t.Fatalf("got %q", got)
	}
}
