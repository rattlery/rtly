package gaps_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/gaps"
	"github.com/rattlery/rtly/internal/ide"
)

func find(t *testing.T, text, name string) *gaps.Result {
	t.Helper()

	file := ide.Read("lib.rt", text)
	source := gaps.NewFinder().Source(file)

	for index := range file.Items {
		if file.Items[index].Name == name {
			return source.Find(t.Context(), &file.Items[index])
		}
	}

	t.Fatalf("no function %s", name)

	return nil
}

func line(found *gaps.Result) string {
	if found == nil {
		return ""
	}

	var out strings.Builder

	fmt.Fprintf(&out, "%s", found.Title())

	for _, one := range found.Gaps {
		fmt.Fprintf(&out, "; %s -> %s, also %s", one.Inputs, one.Code, strings.Join(one.Also, " "))
	}

	return out.String()
}

func TestContractWithAKnownGap(t *testing.T) {
	t.Parallel()

	got := line(find(t, `pub fn smaller(a: u32, b: u32) -> u32
    ensures { result ≤ a × result ≤ b }
{
    if a < b { a } else { b }
}`, "smaller"))

	// Any number at most the smaller one passes, so the code's 1 leaves 0 open.
	want := "Contract also allows 0 when a = 1, b = 1; "
	if !strings.HasPrefix(got, want) || !strings.Contains(got, "a = 1, b = 1 -> 1, also 0") {
		t.Fatal(got)
	}
}

func TestConstantsOfWhatTheFunctionCalls(t *testing.T) {
	t.Parallel()

	got := line(find(t, `fn upper(b: u8) -> bool { b >= b'A' && b <= b'Z' }
pub fn lower(b: u8) -> u8
    ensures { result ≤ b }
{ if upper(b) { b + 32 } else { b } }`, "lower"))

	// The code breaks this contract only for the letters that the called function names.
	if got != "" {
		t.Fatal(got)
	}
}

func TestCompleteContract(t *testing.T) {
	t.Parallel()

	got := line(find(t, `pub fn smaller(a: u32, b: u32) -> u32
    ensures { (a < b → result ≡ a) × (b ≤ a → result ≡ b) }
{
    if a < b { a } else { b }
}`, "smaller"))
	if !strings.HasPrefix(got, "No other answer found in ") {
		t.Fatal(got)
	}
}

func TestRequiresForbidsTheGap(t *testing.T) {
	t.Parallel()

	const code = `pub fn keep(x: u32) -> u32
    %s
    ensures { result ≤ x }
{
    x
}`

	open := line(find(t, fmt.Sprintf(code, ""), "keep"))
	if !strings.HasPrefix(open, "Contract also allows ") {
		t.Fatal(open)
	}

	shut := line(find(t, fmt.Sprintf(code, "requires { x ≡ 0 }"), "keep"))
	if shut != "No other answer found in 1 try" {
		t.Fatal(shut)
	}

	none := find(t, fmt.Sprintf(code, "requires { x < 0 }"), "keep")
	if none != nil {
		t.Fatal(line(none))
	}
}

// listed checks one line of the overflow test: the code's sum fits, and so does every answer.
func listed(t *testing.T, part string) {
	t.Helper()

	var first, second, code int

	_, err := fmt.Sscanf(part, "a = %d, b = %d -> %d,", &first, &second, &code)
	if err != nil || first+second > 255 || code != first+second {
		t.Fatal(part, err)
	}

	_, answers, _ := strings.Cut(part, "also ")
	for also := range strings.FieldsSeq(answers) {
		n, err := strconv.Atoi(also)
		if err != nil || n < first || n > 255 {
			t.Fatal(part, err)
		}
	}
}

func TestOverflowIsNeverShownAsAnAnswer(t *testing.T) {
	t.Parallel()

	// The sum of the two largest inputs does not fit, so such inputs are not used, and no
	// answer outside u8 is ever listed.
	got := line(find(t, `pub fn add(a: u8, b: u8) -> u8
    requires { a ≥ 250 }
    ensures { result ≥ a }
{
    a + b
}`, "add"))
	if !strings.HasPrefix(got, "Contract also allows ") {
		t.Fatal(got)
	}

	for _, part := range strings.Split(got, "; ")[1:] {
		listed(t, part)
	}
}

func TestOverflowAsTheCodeAndTheContractDefineIt(t *testing.T) {
	t.Parallel()

	wraps := line(find(t, `pub fn next(a: u8) -> u8
    ensures { a < 255 → result ≡ a + 1 }
{
    a.wrapping_add(1)
}`, "next"))
	if !strings.Contains(wraps, "a = 255 -> 0, also ") {
		t.Fatal(wraps)
	}

	// In a contract a + b has no upper limit.
	lifted := line(find(t, `pub fn add(a: u8, b: u8) -> Option<u8>
    ensures { a + b < 2 ^ 8 → result ≡ Some (a + b) }
    ensures { 2 ^ 8 ≤ a + b → result ≡ None }
{
    a.checked_add(b)
}`, "add"))
	if !strings.HasPrefix(lifted, "No other answer found in ") {
		t.Fatal(lifted)
	}
}

func TestLoopThatNeverEnds(t *testing.T) {
	t.Parallel()

	began := time.Now()

	for _, body := range []string{
		"loop {} ",
		"let mut n = x; while true { n = n.wrapping_add(1); } n",
		"spin(x)",
		"for i in 0..u64::MAX {} x",
	} {
		text := "fn spin(x: u64) -> u64 { spin(x) }\nfn stuck(x: u64) -> u64\n" +
			"    ensures { result ≤ x }\n{ " + body + " }"
		if found := find(t, text, "stuck"); found != nil {
			t.Fatal(body, line(found))
		}
	}

	if spent := time.Since(began); spent > 30*time.Second {
		t.Fatal(spent)
	}
}

func TestFileOfFiveThousandFunctions(t *testing.T) {
	t.Parallel()

	var text strings.Builder
	for index := range 5000 {
		fmt.Fprintf(&text, "pub fn f%d(a: u32, b: u32) -> u32\n"+
			"    ensures { result ≤ a }\n{ if a < b { a } else { b } }\n", index)
	}

	file := ide.Read("lib.rt", text.String())
	finder := gaps.NewFinder()
	known := func() int {
		out := 0
		source := finder.Source(file)

		for index := range file.Items {
			if _, ok := source.Kept(&file.Items[index]); ok {
				out++
			}
		}

		return out
	}

	began := time.Now()

	finder.Source(file).All(t.Context(), never)

	if spent := time.Since(began); spent > gaps.PerFile+15*time.Second {
		t.Fatal(spent)
	}

	first := known()
	if first == 0 {
		t.Fatal("nothing was looked at")
	}

	// The next pass goes on where this one stopped.
	finder.Source(file).All(t.Context(), never)

	if second := known(); first < len(file.Items) && second <= first {
		t.Fatal(first, second)
	}
}

func never() bool { return false }

func TestNoLineWhereNothingIsCertain(t *testing.T) {
	t.Parallel()

	for what, text := range map[string]string{
		"no ensures":        "fn f(x: u32) -> u32 { x }",
		"a ghost function":  "fn f(x: u32) -> u32 ensures { result ≡ specs.f x } { x }",
		"an unknown call":   "fn f(x: u32) -> u32 ensures { result ≤ x } { other(x) }",
		"a struct":          "fn f(x: Point) -> u32 ensures { result ≤ 1 } { x.a }",
		"a generic":         "fn f<T>(x: T) -> T ensures { ⊤ } { x }",
		"a method":          "impl S { fn f(&self) -> u32 ensures { result ≤ 1 } { 0 } }",
		"a wrong reading":   "fn f(x: u32) -> u32 ensures { result < x } { x }",
		"own Option":        "struct Option; fn f(x: u32) -> u32 ensures { result ≤ x } { x }",
		"mixed connectives": "fn f(x: u32) -> u32 ensures { result ≡ x × ⊤ ⊎ ⊥ } { x }",
		"a unit result":     "fn f(x: u32) ensures { x ≥ 0 } { }",
		"deep brackets": "fn f(x: u32) -> u32 ensures { result ≤ x } { " +
			strings.Repeat("(", 3000) + "x" + strings.Repeat(")", 3000) + " }",
		"deep contract": "fn f(x: u32) -> u32 ensures { " +
			strings.Repeat("(", 3000) + "⊤" + strings.Repeat(")", 3000) + " } { x }",
		"a huge power": "fn f(x: u32) -> u32 ensures { result < 9 ^ 999999999 } { x }",
		"a signed mix": "fn f(x: u32, y: i32) -> u32 ensures { result < x + y } { x }",
		// The compiler gives a bare number no meaning beside a signed term.
		"a signed bound": "fn f(x: i32) -> i32 ensures { result ≤ 100 } { 0 }",
		"a signed step":  "fn f(x: i64) -> i64 ensures { x - 1 < result } { x }",
		"a signed some":  "fn f(x: i8) -> Option<i8> ensures { result ≠ Some 1 } { None }",
	} {
		if found := find(t, text, "f"); found != nil {
			t.Error(what, line(found))
		}
	}
}

func TestRustAsTheCodeMeansIt(t *testing.T) {
	t.Parallel()

	for what, text := range map[string]string{
		"a loop over a slice": `fn f(xs: &[u32]) -> u32
    requires { length xs.now ≤ 5 }
    ensures { result ≤ length xs.now }
{ let mut n = 0; for &x in xs { if x > 2 { n += 1; } } n }`,
		"an index loop": `fn f(xs: &[u8]) -> usize
    ensures { result ≤ length xs.now }
{ let mut i = 0; while i < xs.len() { if xs[i] == 0 { break; } i += 1; } i }`,
		"match and try": `fn half(x: u32) -> Option<u32> { if x % 2 == 0 { Some(x / 2) } else { None } }
fn f(x: u32) -> Option<u32>
    ensures { x % 4 ≡ 0 → result ≡ Some (x / 4) }
{ let y = half(x)?; match y { 0 => Some(0), n => half(n) } }`,
		"tuples and casts": `const STEP: u64 = 10;
fn f(p: (u8, u8)) -> (u64, bool)
    ensures { result.0 ≡ p.0 + p.1 + 10 }
{ let (a, b) = p; (a as u64 + u64::from(b) + STEP, a < b) }`,
		"recursion": `fn f(n: u32) -> u32
    requires { n ≤ 10 }
    ensures { result ≥ n }
{ if n == 0 { 0 } else { f(n - 1) + 1 } }`,
		"named result": `fn f(a: i32, b: i32) -> (out: i32)
    ensures { out ≥ a × out ≥ b }
{ a.max(b) }`,
	} {
		if found := find(t, text, "f"); found == nil {
			t.Error(what, "was not read")
		}
	}
}

func TestTitleNamesTwoParameters(t *testing.T) {
	t.Parallel()

	got := find(t, `pub fn f(a: u32, b: u32, c: u32) -> u32
    ensures { result ≤ a }
{ a }`, "f").Title()
	if !strings.HasPrefix(got, "Contract also allows ") || !strings.HasSuffix(got, ", …") ||
		strings.Contains(got, "c = ") {
		t.Fatal(got)
	}
}

func TestLongValuesAreCut(t *testing.T) {
	t.Parallel()

	got := line(find(t, `pub fn f(p: (u64, u64)) -> (u64, u64)
    requires { p.0 ≥ 18446744073709551000 }
    requires { p.1 ≥ 18446744073709551000 }
    ensures { result.0 ≤ p.0 }
{ p }`, "f"))
	if !strings.Contains(got, "…") || strings.Contains(got, "p = (18446744073709551") {
		t.Fatal(got)
	}
}

func TestAlwaysTrueContractHasNoLine(t *testing.T) {
	t.Parallel()

	for _, clauses := range []string{
		"ensures { ⊤ }", "ensures { true } ensures { result ≡ result }",
	} {
		if found := find(t, "fn f(x: u32) -> u32 "+clauses+" { x }", "f"); found != nil {
			t.Error(clauses, line(found))
		}
	}

	// One clause that says something is enough for a line.
	if find(t, "fn f(x: u32) -> u32 ensures { ⊤ } ensures { result ≤ x } { x }", "f") == nil {
		t.Error("no line")
	}
}

func TestOwnInputs(t *testing.T) {
	t.Parallel()

	file := ide.Read("lib.rt", `fn f(x: u32, y: Option<u32>) -> u32
    requires { x < 10 }
    ensures { result ≤ x }
{ x - y.unwrap_or(0) }`)
	source := gaps.NewFinder().Source(file)
	item := &file.Items[0]

	try := func(inputs ...string) string {
		out, err := source.Try(t.Context(), item, inputs)

		return fmt.Sprintf(
			"%v|%v|%s|%s|%v",
			out.Allowed,
			out.Panics,
			out.Code,
			strings.Join(out.Also, " "),
			err,
		)
	}

	for want, got := range map[string]string{
		"true|false|2|0 1 3|<nil>":               try("3", "Some(1)"),
		"false|false|||<nil>":                    try("10", "None"),
		"true|true|||<nil>":                      try("0", "Some(1)"),
		"false|false|||" + gaps.ErrInput.Error(): try("x", "None"),
		"false|false|||" + gaps.ErrCount.Error(): try("1"),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
