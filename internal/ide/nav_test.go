package ide_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

// spot is the offset behind the text before "|" of the marker in the file.
func spot(t *testing.T, file *ide.File, marker string) int {
	t.Helper()

	before, after, _ := strings.Cut(marker, "|")

	start := strings.Index(file.Text, before+after)
	if start < 0 {
		t.Fatalf("%s has no %q", file.Path, before+after)
	}

	return start + len(before)
}

func names(found []ide.Target) []string {
	out := make([]string, 0, len(found))
	for index := range found {
		out = append(out, found[index].Item.Path)
	}

	return out
}

func wants(t *testing.T, what string, got []string, want ...string) {
	t.Helper()

	for _, name := range want {
		if !slices.Contains(got, name) {
			t.Errorf("%s gives %v, without %s", what, got, name)
		}
	}
}

func wantsCalls(t *testing.T, snapshot *ide.Snapshot, function *ide.Target) {
	t.Helper()

	made := snapshot.Calls(*function)
	calls := make([]string, 0, len(made))

	for index := range made {
		calls = append(calls, made[index].To.Item.Path)
	}

	wants(t, "calls of hash_form", calls, "hex_digit")

	into := snapshot.Callers(*function)
	callers := make([]string, 0, len(into))

	for index := range into {
		callers = append(callers, into[index].From.Item.Path)
	}

	wants(t, "callers of hash_form", callers, "main")
}

func TestNavigation(t *testing.T) {
	t.Parallel()

	root, snapshot := open(t)
	path := func(name string) (string, *ide.File) {
		full := filepath.Join(root, filepath.FromSlash(name))

		return full, snapshot.File(full)
	}

	ring, file := path("ring-buffer/src/lib.rt")
	wants(
		t,
		"members behind self.",
		names(snapshot.Members(ring, spot(t, file, "self.|buf.len()"))),
		"RingBuffer::buf",
		"RingBuffer::len",
		"RingBuffer::push",
	)
	wants(t, "members behind RingBuffer::",
		names(snapshot.Members(ring, spot(t, file, "RingBuffer::|new(4)"))), "RingBuffer::new")
	wants(
		t,
		"names in push",
		names(snapshot.Visible(ring, spot(t, file, "self.head = |self.slot(1)"))),
		"self",
		"item",
		"RingBuffer",
	)
	wants(
		t,
		"type of rb",
		names(snapshot.TypeOf(ring, spot(t, file, "assert!(r|b.len() == 0)"))),
		"RingBuffer",
	)

	lib, file := path("accept/src/lib.rt")
	function := snapshot.At(lib, spot(t, file, "fn hash_|form"))
	wants(t, "a function", names(function), "hash_form")

	linked := snapshot.Implementations(function[0])

	kinds := make([]ide.Kind, 0, len(linked))
	for index := range linked {
		kinds = append(kinds, linked[index].Item.Kind)
	}

	if !slices.Equal(kinds, []ide.Kind{ide.Spec, ide.Proof}) {
		t.Fatalf("hash_form is linked to %v", kinds)
	}

	wants(t, "the way back", names(snapshot.Implementations(linked[0])), "hash_form")

	wantsCalls(t, snapshot, &function[0])
	wants(t, "symbols", names(snapshot.Symbols("hash_f", 5)), "hash_form")
}

const made = `
struct Shape { side: u32 }

trait Area {
    fn area(&self) -> u32;
    fn twice(&self) -> u32 { self.area() * 2 }
}

impl Area for Shape {
    fn area(&self) -> u32 { self.side * self.side }
}

fn one() -> u32 {
    let x = 1;
    let x = x + 1;
    let shape = Shape { side: x };
    shape.twice()
}

macro_rules! make { () => { one() }; }
`

func TestNamesThatNeedCare(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	name := filepath.Join(dir, "src", "lib.rt")

	project := ide.Open(dir)
	project.Edit(name, made)

	snapshot, err := project.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	file := snapshot.File(name)
	under := func(marker string) []ide.Target { return snapshot.At(name, spot(t, file, marker)) }

	first, second := under("let |x = 1"), under("let |x = x + 1")
	if len(first) != 1 || len(second) != 1 || first[0].Item.At == second[0].Item.At {
		t.Fatalf("the two x are %v and %v", first, second)
	}

	if old := under("= |x + 1"); len(old) != 1 || old[0].Item.At != first[0].Item.At {
		t.Errorf("the x in its own let is %v", old)
	}

	if refs := snapshot.References(second[0]); len(refs) != 1 {
		t.Errorf("the second x is used %d times", len(refs))
	}

	area := under("fn |area(&self) -> u32;")
	wants(t, "bodies of Area::area", names(snapshot.Implementations(area[0])), "Shape::area")
	wants(t, "impls of Area", names(snapshot.Implementations(under("trait |Area")[0])), "Shape")
	wants(t, "a method of the trait", names(under("shape.|twice")), "Area::twice")

	inMacro := under("() => { |one()")
	if len(inMacro) != 1 || inMacro[0].Sure != ide.Unknown {
		t.Errorf("a name in a macro is %v", inMacro)
	}
}

const (
	bigFiles = 200
	perFile  = 1000
)

func bigFile(number int) string {
	head := fmt.Sprintf("pub struct Kind%d { pub size: u32 }\n\nimpl Kind%[1]d {\n", number)
	steps := []string{head}

	for line, one := 0, 0; line < perFile; line, one = line+7, one+1 {
		steps = append(steps, fmt.Sprintf("    pub fn step%d(&self, by: u32) -> u32 {\n"+
			"        let mut total = self.size;\n"+
			"        total += by;\n"+
			"        total += shared(self.step%d(by));\n"+
			"        total\n    }\n\n", one, max(one-1, 0)))
	}

	return strings.Join(append(steps, "}\n"), "")
}

func BenchmarkFirstAnswer(b *testing.B) {
	dir := bigProject(b)
	edited := filepath.Join(dir, "src", "part7.rt")

	for b.Loop() {
		snapshot, err := ide.Open(dir).Wait(context.Background())
		if err != nil {
			b.Fatal(err)
		}

		offset := strings.LastIndex(snapshot.File(edited).Text, "shared")
		if len(snapshot.At(edited, offset)) != 1 {
			b.Fatal("no definition")
		}
	}
}

func BenchmarkReadAhead(b *testing.B) {
	dir := bigProject(b)

	for b.Loop() {
		snapshot, err := ide.Open(dir).Wait(context.Background())
		if err != nil {
			b.Fatal(err)
		}

		snapshot.Prepare()
	}
}

// bigProject writes the 200,000 lines.
func bigProject(tb testing.TB) string {
	tb.Helper()

	dir := tb.TempDir()
	source := filepath.Join(dir, "src")

	err := os.MkdirAll(source, 0o700)
	if err != nil {
		tb.Fatal(err)
	}

	files := map[string]string{}
	modules := make([]string, 0, 1+bigFiles)
	modules = append(modules, "pub fn shared(x: u32) -> u32 { x }\n")

	for number := range bigFiles {
		modules = append(modules, fmt.Sprintf("pub mod part%d;\n", number))
		files[fmt.Sprintf("part%d.rt", number)] = bigFile(number)
	}

	files["lib.rt"] = strings.Join(modules, "")

	for name, text := range files {
		err = os.WriteFile(filepath.Join(source, name), []byte(text), 0o600)
		if err != nil {
			tb.Fatal(err)
		}
	}

	return dir
}

//nolint:paralleltest // it counts the allocations of the whole program, so it runs alone
func TestAnswersStayFastWhileTyping(t *testing.T) {
	dir := bigProject(t)
	project := ide.Open(dir)

	snapshot, err := project.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	whole := allocated(snapshot.Prepare)
	edited := filepath.Join(dir, "src", "part7.rt")
	text := bigFile(7)
	worst := map[string]uint64{}
	limits := map[string]uint64{}
	counted := func(what string, limit uint64, ask func()) {
		worst[what], limits[what] = max(worst[what], allocated(ask)), limit
	}

	few, many := whole/32, whole/4

	for key := range 20 {
		project.Edit(
			edited,
			text+"\nfn typed() { let value"+strings.Repeat("x", key)+" = shared(1); }\n",
		)
		now := project.Now()
		offset := strings.LastIndex(now.File(edited).Text, "shared")
		found := []ide.Target{}

		counted("definition", few, func() { found = now.At(edited, offset) })
		counted("visible", few, func() { now.Visible(edited, offset) })
		counted("symbols", few, func() { now.Symbols("step1", 50) })
		counted(
			"members",
			few,
			func() { now.Members(edited, strings.Index(text, "self.size")+len("self.")) },
		)

		if key%5 == 0 {
			counted("references", many, func() { now.References(found[0]) })
			counted("callers", many, func() { now.Callers(found[0]) })
		}
	}

	for what, took := range worst {
		t.Logf("%s allocated %d of %d at most", what, took, limits[what])

		if took > limits[what] {
			t.Errorf("%s allocated %d bytes, over %d", what, took, limits[what])
		}
	}
}

func allocated(work func()) uint64 {
	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	work()
	runtime.ReadMemStats(&after)

	return after.TotalAlloc - before.TotalAlloc
}
