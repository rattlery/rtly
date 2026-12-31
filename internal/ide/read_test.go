package ide_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/ide"
)

const sample = `use acme::{hex, codec::Frame as Wire};

/// Doubles.
#[total]
pub fn double<T: Fn(u8) -> u8>(x: u64) -> u64
    requires { x < 100 }
    ensures ok { result == x * 2 }
{
    let _ = "} not a brace"; // {
    x * 2
}

pub struct Point {
    pub x: u64,
    y: Vec<(u8, u8)>,
}

pub enum Shape {
    Dot,
    Line(Point, Point),
}

impl Point {
    pub fn zero() -> Point {
        todo!()
    }
}

pub const LIMIT: [u8; 2] = [1, 2];

#[cfg(test)]
mod tests {
    #[test]
    fn doubles() {}
}
`

func TestReadNamesEveryItem(t *testing.T) {
	t.Parallel()

	file := ide.Read("src/lib.rt", sample)

	got := make([]string, 0, len(file.Items))

	for index := range file.Items {
		item := &file.Items[index]
		got = append(got, item.Path)

		line := sample[:item.At.Start]
		line = line[strings.LastIndexByte(line, '\n')+1:]

		if !strings.Contains(sample[len(sample[:item.At.Start])-len(line):], item.Name) {
			t.Errorf("%s is not on its line", item.Path)
		}
	}

	want := "double Point Point::x Point::y Shape Shape::Dot Shape::Line Point Point::zero " +
		"LIMIT tests tests::doubles"
	if strings.Join(got, " ") != want {
		t.Fatalf("items: %s", strings.Join(got, " "))
	}

	checkDetails(t, &file.Items[0])
	checkFile(t, file)
	checkHashAndTokens(t, &file.Items[0])
}

func checkDetails(t *testing.T, double *ide.Item) {
	t.Helper()

	if len(double.Clauses) != 2 || double.Clauses[0].Text != "x < 100" ||
		double.Clauses[1].Name != "ok" || double.Doc != "Doubles." || !double.Public ||
		double.Signature != "pub fn double<T: Fn(u8) -> u8>(x: u64) -> u64" {
		t.Fatalf("double: %+v", double)
	}
}

func checkFile(t *testing.T, file *ide.File) {
	t.Helper()

	if !file.Items[len(file.Items)-1].Test || len(file.Holes) != 1 || len(file.Broken) != 0 {
		t.Fatalf("holes %v, broken %v", file.Holes, file.Broken)
	}

	if len(file.Uses) != 2 || file.Uses[1].Name != "Wire" ||
		file.Uses[1].Path != "acme::codec::Frame" {
		t.Fatalf("uses: %+v", file.Uses)
	}
}

func checkHashAndTokens(t *testing.T, double *ide.Item) {
	t.Helper()

	file := ide.Read("src/lib.rt", sample)

	noted := ide.Read("src/lib.rt", strings.Replace(sample, "x * 2\n}", "x * 2 // twice\n}", 1))
	changed := ide.Read("src/lib.rt", strings.Replace(sample, "x * 2\n}", "x * 3\n}", 1))
	plain := ide.Read("src/lib.rt", strings.Replace(sample, "x * 2\n}", "x * 2 \n}", 1))

	if noted.Items[0].Hash != plain.Items[0].Hash || changed.Items[0].Hash == double.Hash {
		t.Fatal("the hash does not follow the code")
	}

	if len(file.Tokens()) == 0 ||
		file.Enclosing(strings.Index(sample, "x * 2\n")).Name != "double" {
		t.Fatal("no tokens or no enclosing item")
	}
}

func TestReadNeverPanicsOnAPrefix(t *testing.T) {
	t.Parallel()

	for _, text := range []string{sample, "r#\"x\"# 'a b'\\'' /* /* */ ) ] } impl for < use a::{"} {
		for end := range len(text) + 1 {
			file := ide.Read("a.rt", text[:end])
			file.Tokens()
			file.Enclosing(end)
		}
	}
}

func TestEditIsQuickAndNowNeverWaits(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	big := strings.Repeat("pub fn one(x: u64) -> u64 {\n    x\n}\n\n", 50_000)
	name := filepath.Join(dir, "lib.rt")

	err := os.WriteFile(name, []byte(big), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	project := ide.Open(dir)
	project.Now()

	edited := big + "fn two() {}\n"
	started := time.Now()

	project.Edit(name, edited)

	if took := time.Since(started); took > 5*time.Millisecond {
		t.Errorf("Edit took %v", took)
	}

	snapshot, err := project.Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if got := snapshot.Symbols("two", 1); len(got) != 1 || got[0].Item.Name != "two" {
		t.Fatalf("symbols: %v", got)
	}
}

func TestSnapshotFollowsUsePaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	files := map[string]string{
		"rtly.lock":   "",
		"src/lib.rt":  "mod text;\nuse text::upper;\npub fn run() { upper(); text::upper() }\n",
		"src/text.rt": "pub fn upper() {}\n",
	}

	for name, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o700)
		if err == nil {
			err = os.WriteFile(full, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	snapshot, err := ide.Open(dir).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	lib := filepath.Join(dir, "src", "lib.rt")
	found := snapshot.At(lib, strings.Index(files["src/lib.rt"], "upper();"))

	if len(found) != 1 || filepath.Base(found[0].File) != "text.rt" {
		t.Fatalf("at: %+v", found)
	}

	if calls := snapshot.Callers(found[0]); len(calls) != 2 || calls[0].From.Item.Name != "run" {
		t.Fatalf("callers: %+v", calls)
	}

	run := snapshot.Symbols("run", 0)
	if calls := snapshot.Calls(run[0]); len(calls) != 2 {
		t.Fatalf("calls: %+v", calls)
	}
}
