package judge_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/root"
)

const (
	full    = "github.com/acme/lib"
	version = "1.0.0"
	lib     = "pub fn sure() ensures { ⊤ } {}\npub fn open() ensures { ⊤ } {}\npub fn bare() {}\n" +
		"mod a {\n    pub fn twice() ensures { ⊤ } {}\n}\nmod b {\n    pub fn twice() ensures { ⊤ } {}\n}\n"
	claimed = `{"properties":[{"name":"sure","status":"proved","covers":"acme__lib::sure"},` +
		`{"name":"open","status":"assumed","covers":"acme__lib::open"},` +
		`{"name":"twice","status":"proved","covers":"acme__lib::twice"},` +
		`{"name":"open_too","status":"proved","covers":"acme__lib::open"}]}`
	app = "use acme__lib::{a, bare, open, sure};\n" +
		"fn main() {\n    sure();\n    open();\n    bare();\n    a::twice();\n}\n"
)

const (
	sure = "sure"
	open = "open"
	bare = "bare"
)

type project struct {
	hub    *fetchtest.Hub
	client *fetch.Client
	items  map[string]calls.Function
	dir    string
	row    lock.Package
}

func newProject(t *testing.T, kind string) *project {
	t.Helper()

	hub := fetchtest.NewImported(t, "acme", "lib", map[string]fetchtest.Release{version: {
		Time: time.Time{}, Claims: claimed,
		Data: fetchtest.TarFiles(t, "module a\n", "{}", map[string]string{"lib.rt": lib}),
	}}, kind, "")
	out := &project{
		hub:    hub,
		client: hub.Client(),
		items:  map[string]calls.Function{},
		dir:    t.TempDir(),
		row: lock.Package{
			Name:      "",
			Version:   "",
			SHA256:    "",
			Publisher: "",
			Index:     0,
			Direct:    false,
			Signed:    "",
			Module:    "",
		},
	}

	_, err := out.client.Add(context.Background(), out.dir, full)
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(out.dir)
	if err != nil {
		t.Fatal(err)
	}

	out.row = file.Packages[0]

	err = os.WriteFile(filepath.Join(out.dir, "main.rt"), []byte(app), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	found, err := calls.Scan(os.DirFS(out.dir), []calls.Package{
		{Files: os.DirFS(graph.Folder(out.dir, full, version)), Name: full, Version: version},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, item := range found.Used[0].Functions {
		out.items[item.Name[len("acme__lib::"):]] = item
	}

	return out
}

func (proj *project) words(t *testing.T, want map[string]string) map[string]judge.Answer {
	t.Helper()

	pkg := judge.Load(context.Background(), proj.client, proj.dir, &proj.row)
	out := map[string]judge.Answer{}

	for name, word := range want {
		item, found := proj.items[name]
		if !found {
			t.Fatalf("no call of %s in %v", name, proj.items)
		}

		out[name] = pkg.Proof(&item)
		if out[name].Word != word || out[name].Reason == "" {
			t.Errorf("%s: %+v, want %s", name, out[name], word)
		}
	}

	return out
}

func unknown() map[string]string {
	return map[string]string{sure: judge.NotKnown, open: judge.NotKnown, bare: judge.NotKnown}
}

func TestProofWords(t *testing.T) {
	t.Parallel()

	newProject(t, "").words(t, map[string]string{
		sure: judge.ProvedByPublisher, open: judge.NotProved, bare: judge.NoContract,
		"a::twice": judge.NotKnown,
	})
	newProject(t, "import").words(t, map[string]string{sure: judge.ProvedAtImport})
}

func TestProofNotKnownForAChangedFile(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")

	err := os.WriteFile(filepath.Join(graph.Folder(proj.dir, full, version), "lib.rt"),
		[]byte(lib+"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	proj.words(t, unknown())
}

func TestProofNotKnownForADamagedArchive(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	proj.hub.Mutate = func(path string, body []byte) []byte {
		if filepath.Base(path) == proj.hub.Sum {
			return append(slices.Clone(body), 0)
		}

		return body
	}

	proj.words(t, unknown())
}

func TestProofNotKnownWithoutClaims(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	proj.hub.DropClaims("acme/lib", version)
	proj.words(t, unknown())
}

func TestProofNotKnownUnderADispute(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	proj.hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong claim"}]}`

	got := proj.words(t, map[string]string{sure: judge.ProvedByPublisher, open: judge.NotProved})
	if !slices.Contains(got[sure].Doubts, "disputed: wrong claim") {
		t.Fatal(got[sure].Doubts)
	}
}

func TestProofReasonWithOneOfTwoClaimsProved(t *testing.T) {
	t.Parallel()

	got := newProject(t, "").words(t, map[string]string{open: judge.NotProved})
	if got[open].Reason != "the claims do not prove all of the package's function" {
		t.Fatal(got[open].Reason)
	}
}

func TestProofNotKnownWhenASecondFetchWouldBeDamaged(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	served := 0
	proj.hub.Mutate = func(path string, body []byte) []byte {
		if filepath.Base(path) != proj.hub.Sum {
			return body
		}

		served++
		if served > 1 {
			return append(slices.Clone(body), 0)
		}

		return body
	}

	err := os.WriteFile(filepath.Join(graph.Folder(proj.dir, full, version), "lib.rt"),
		[]byte(lib+"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	proj.words(t, unknown())
}

func TestProofNotKnownUnderAnOverride(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	module := "local_path_override(module_name = \"" + proj.row.ModuleName() + "\", path = \"x\")\n"

	err := os.WriteFile(filepath.Join(proj.dir, "MODULE.bazel"), []byte(module), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got := proj.words(t, map[string]string{sure: judge.NotKnown})
	want := "MODULE.bazel has a local_path_override of " + proj.row.ModuleName() +
		": Bazel may build something else than rtly checks."

	if !strings.Contains(got[sure].Reason, want) {
		t.Fatal(got[sure].Reason)
	}
}

func TestProofNotKnownUnderAnRtlyOverride(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	module := proj.row.ModuleName()

	err := os.WriteFile(filepath.Join(proj.dir, ".rtly", "override.bazelrc"),
		[]byte("# "+full+" "+t.TempDir()+"\ncommon --override_module="+module+
			"=%workspace%/.rtly/override/"+module+"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got := proj.words(t, map[string]string{sure: judge.NotKnown})
	if !strings.HasPrefix(got[sure].Reason, "rtly override is in force") {
		t.Fatal(got[sure].Reason)
	}
}

func TestProofNotKnownUnderAHigherVersionThatBazelBuilds(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	other := proj.row
	other.Name, other.Module, other.Signed = "github.com/acme/other", "", ""

	file, err := lock.Read(proj.dir)
	if err != nil {
		t.Fatal(err)
	}

	err = lock.Write(proj.dir, file.With(&other))
	if err != nil {
		t.Fatal(err)
	}

	folder := graph.Folder(proj.dir, other.Name, other.Version)

	err = os.MkdirAll(folder, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	for path, text := range map[string]string{
		filepath.Join(folder, "rattlery.json"):  `{"deps":[{"name":"` + full + `","version":"2.0.0"}]}`,
		filepath.Join(proj.dir, "MODULE.bazel"): "",
	} {
		err = os.WriteFile(path, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	got := proj.words(t, map[string]string{sure: judge.NotKnown})
	if !strings.Contains(got[sure].Reason, "Bazel builds "+full+" 2.0.0 and not "+version) {
		t.Fatal(got[sure].Reason)
	}
}

func TestProofRefusesAFunctionOfAnotherVersion(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")

	found, err := calls.Scan(os.DirFS(proj.dir), []calls.Package{
		{Files: os.DirFS(graph.Folder(proj.dir, full, version)), Name: full, Version: "2.0.0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	pkg := judge.Load(context.Background(), proj.client, proj.dir, &proj.row)

	for _, item := range found.Used[0].Functions {
		got := pkg.Proof(&item)
		if got.Word != judge.NotKnown || !strings.Contains(got.Reason, full+"@"+version) {
			t.Fatal(got)
		}
	}
}

func TestProofDatesASavedAnswer(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	proj.client.CacheDir = t.TempDir()

	online := proj.words(t, map[string]string{sure: judge.ProvedByPublisher})
	if online[sure].AsOf != "" {
		t.Fatal(online[sure].AsOf)
	}

	proj.client.Offline = true

	pkg := judge.Load(context.Background(), proj.client, proj.dir, &proj.row)
	item := proj.items[sure]

	if got := pkg.Proof(&item); got.AsOf != time.Now().Format(time.DateOnly) {
		t.Fatalf("%+v", got)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) { return t(req) }

func signer(t *testing.T) hybrid.Signer { //nolint:ireturn // hybrid returns the interface
	t.Helper()

	_, out, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func verdictLine(t *testing.T, sum string, names []string) []byte {
	t.Helper()

	verdict := recheck.Verdict{
		Kind: recheck.KindVerdict, Name: full, Version: version, SHA256: "sha256:" + sum,
		CompilerHash: "sha256:" + sum, ToolchainHash: "sha256:" + sum,
		Time: "2026-01-02T03:04:05Z", Method: recheck.Method, Properties: nil,
	}
	for _, name := range names {
		verdict.Properties = append(verdict.Properties, recheck.Property{Name: name, Proved: true})
	}

	line, err := verdict.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return line
}

// recheckedBy adds a logged re-check whose signed verdict proves the names.
func (proj *project) recheckedBy(t *testing.T, names ...string) {
	t.Helper()

	rootKey, checker := signer(t), signer(t)

	body, err := root.Sign(rootKey, &root.File{
		Format:  1,
		Version: 1,
		Root:    root.Keys{Keys: []hybrid.PublicKey{rootKey.Public()}},
		Hub: root.Hub{
			Origin:  logcheck.Origin,
			Keys:    []hybrid.PublicKey{proj.hub.Keys.Hybrid},
			Retired: nil,
		},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{checker.Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: []string{}, Required: 0},
		Sources:   []root.Source{{API: "", Static: "https://files.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	line := verdictLine(t, proj.hub.Sum, names)

	envelope, err := hybrid.Seal(checker, hybrid.ContextStatement, line)
	if err != nil {
		t.Fatal(err)
	}

	index := proj.hub.Append(t, fmt.Sprintf(
		`{"kind":"recheck","name":%q,"version":%q,"sha256":%q,"result":"match","total":1}`,
		full, version, proj.hub.Sum,
	))
	proj.hub.Verdict = string(line) + "\n" + string(envelope) + "\n"
	proj.hub.Package = fmt.Sprintf(
		`{"versions":[{"version":%q,"recheck":{"log_index":%d}}]}`, version, index,
	)
	proj.client = proj.hub.Client()
	proj.client.RootKeys = []hybrid.PublicKey{rootKey.Public()}
	proj.client.StateDir = t.TempDir()
	proj.client.HTTP = &http.Client{
		Transport: transport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/root.json" {
				return http.DefaultTransport.RoundTrip(req)
			}

			answer := httptest.NewRecorder()
			_, _ = answer.Write(body) //nolint:errcheck // a buffer

			return answer.Result(), nil
		}),
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       0,
	}
}

func TestProofByRecheck(t *testing.T) {
	t.Parallel()

	proj := newProject(t, "")
	proj.recheckedBy(t, open, sure, "twice")
	proj.words(t, map[string]string{
		sure: judge.ProvedByRecheck, open: judge.ProvedByRecheck, "a::twice": judge.NotKnown,
	})
}
