package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/foldertrust"
	"github.com/rattlery/rtly/internal/ide"
)

type trusting struct {
	server  *Server
	found   *checker
	project string
	file    string
	runs    []string
	said    bytes.Buffer
}

const homeVariable = "HOME"

// newTrusting is a session on a project, as on the machine the compiler runs on. options is what
// the editor sends at start.
func newTrusting(t *testing.T, options string) *trusting {
	t.Helper()

	home := t.TempDir()
	for _, name := range []string{homeVariable, "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, home)
	}

	//nolint:exhaustruct_v5 // filled below
	out := &trusting{project: filepath.Join(t.TempDir(), "app")}
	out.file = filepath.Join(out.project, "lib.rt")

	put(t, filepath.Join(out.project, "rtly.toml"), "trusted = true\n")
	put(t, out.file, checkedSource)

	//nolint:exhaustruct_v5 // nothing is started
	out.server = New("dev", Child{Program: ""}, bazel.ProjectDir)
	out.server.out = &out.said
	out.server.trust(json.RawMessage(options))
	out.found = newChecker(out.server)
	out.found.can = func(uri string) Can {
		can := out.server.Can(uri)
		can.Linux, can.Toolchain = true, true

		return can
	}
	out.found.run = func(_ context.Context, dir string, _ ...string) (json.RawMessage, error) {
		out.runs = append(out.runs, dir)

		return json.Marshal(emptyReport()) //nolint:musttag // rtly reads its own report
	}

	return out
}

func put(t *testing.T, name, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(name), 0o700)
	if err == nil {
		err = os.WriteFile(name, []byte(text), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func (s *trusting) save() {
	s.found.listen(methodSave, s.file)
	s.server.work.Wait()
	s.server.flush()
}

func trustStored(t *testing.T, dir string) {
	t.Helper()

	_, err := foldertrust.Add(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
}

func (s *trusting) offers() []Action {
	//nolint:exhaustruct_v5 // only the file matters
	here := Place{Doc: Document{URI: fileURI(s.file)}}

	return s.server.trustActions(context.Background(), here, ide.Span{Start: 0, End: 0})
}

func (s *trusting) command(t *testing.T) error {
	t.Helper()

	raw, err := json.Marshal(commandParams{
		Command: commandTrust,
		Arguments: []CommandArgs{
			{Folder: fileURI(s.file)}, //nolint:exhaustruct_v5 // a folder only
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.server.trustFolder(context.Background(), raw)
	s.server.flush()

	return err
}

//nolint:paralleltest // sets the environment
func TestWithoutTrustNothingRunsAndItIsSaidOnce(t *testing.T) {
	session := newTrusting(t, `{"check":{"on":"save","arguments":["--x"]}}`)

	session.save()
	session.save()
	session.save()

	said := session.said.String()
	if len(session.runs) != 0 || strings.Count(said, "window/showMessage") != 1 ||
		!strings.Contains(said, "rtly editor trust") {
		t.Error(session.runs, said)
	}

	if env := session.server.childEnv(session.project); env == "" {
		t.Error("a child takes the project's mirror")
	}
}

//nolint:paralleltest // sets the environment
func TestStoredTrustRunsWhereTheEditorSaysNothing(t *testing.T) {
	for _, options := range []string{"", `{}`, `[]`, `{"trusted":null}`} {
		session := newTrusting(t, options)
		trustStored(t, session.project)
		session.save()

		if len(session.runs) != 1 || strings.Contains(session.said.String(), "not trusted") ||
			session.offers() != nil || session.server.childEnv(session.project) != "" {
			t.Error(options, session.runs, session.said.String())
		}
	}
}

//nolint:paralleltest // sets the environment
func TestTheEditorsNoBeatsStoredTrust(t *testing.T) {
	for _, options := range []string{
		`{"trusted":false}`, `{"Trusted":false}`, `{"trusted":"true"}`, `{"trusted":0}`,
	} {
		session := newTrusting(t, options)
		trustStored(t, session.project)
		session.save()

		err := session.command(t)

		if len(session.runs) != 0 || session.offers() != nil || err == nil ||
			strings.Contains(session.said.String(), "rtly editor trust") {
			t.Error(options, session.runs, err, session.said.String())
		}
	}
}

//nolint:paralleltest // sets the environment
func TestALaterNoStandsAndALaterYesGivesNothing(t *testing.T) {
	session := newTrusting(t, `{}`)

	session.server.distrust(json.RawMessage(`{"trusted":true}`))
	session.save()

	if len(session.runs) != 0 {
		t.Error("a changed setting gave trust")
	}

	trustStored(t, session.project)
	session.server.distrust(json.RawMessage(`{"trusted":false}`))
	session.save()

	if len(session.runs) != 0 {
		t.Error("ran after the editor said no")
	}
}

//nolint:paralleltest // sets the environment
func TestTheEditorsYesStands(t *testing.T) {
	session := newTrusting(t, `{"trusted":true}`)
	session.save()

	if len(session.runs) != 1 || session.offers() != nil {
		t.Error(session.runs)
	}
}

//nolint:paralleltest // sets the environment
func TestTrustOfAProjectDoesNotReachABazelProjectAroundIt(t *testing.T) {
	session := newTrusting(t, `{}`)
	put(t, filepath.Join(filepath.Dir(session.project), "MODULE.bazel"), "")
	trustStored(t, session.project)
	session.save()

	if len(session.runs) != 0 {
		t.Error("ran in", session.runs)
	}
}

//nolint:paralleltest // sets the environment
func TestTheCodeActionTrustsTheProject(t *testing.T) {
	session := newTrusting(t, `{}`)

	offered := session.offers()
	if len(offered) != 1 || offered[0].Command.Command != commandTrust || offered[0].Kind != "" ||
		!strings.HasPrefix(offered[0].Title, "Trust this folder (") {
		t.Fatal(offered)
	}

	folders, err := foldertrust.List()
	if err != nil || len(folders) != 0 {
		t.Fatal("trusted by itself", folders, err)
	}

	err = session.command(t)
	session.save()

	if err != nil || len(session.runs) != 1 || session.offers() != nil {
		t.Error(err, session.runs, session.said.String())
	}
}

//nolint:paralleltest // sets the environment
func TestNoCodeActionForALooseFile(t *testing.T) {
	session := newTrusting(t, `{}`)

	err := os.Remove(filepath.Join(session.project, "rtly.toml"))
	if err != nil {
		t.Fatal(err)
	}

	if offered := session.offers(); offered != nil {
		t.Error(offered)
	}
}

//nolint:paralleltest // sets the environment
func TestNoReminderForATrustedFileThatRunsNothing(t *testing.T) {
	session := newTrusting(t, `{}`)
	trustStored(t, session.project)

	name := filepath.Join(session.project, "rtly.toml")

	err := os.Remove(name)
	if err == nil {
		err = os.Mkdir(name, 0o700)
	}

	if err != nil {
		t.Fatal(err)
	}

	session.save()

	if len(session.runs) != 0 || strings.Contains(session.said.String(), "not trusted") {
		t.Error(session.runs, session.said.String())
	}
}

//nolint:paralleltest // sets the environment
func TestATrustedSaveOnWindowsSaysOnceToUseWSL(t *testing.T) {
	session := newTrusting(t, `{}`)
	trustStored(t, session.project)

	session.found.windows = true
	session.found.can = func(uri string) Can {
		can := session.server.Can(uri)
		can.Linux = false

		return can
	}

	session.save()
	session.save()

	if len(session.runs) != 0 ||
		strings.Count(session.said.String(), "Open the folder in WSL") != 1 {
		t.Error(session.runs, session.said.String())
	}
}

//nolint:paralleltest // sets the environment
func TestTheReminderNamesNoActionThatIsNotOffered(t *testing.T) {
	session := newTrusting(t, `{}`)

	err := os.Remove(filepath.Join(session.project, "rtly.toml"))
	if err != nil {
		t.Fatal(err)
	}

	session.save()

	said := session.said.String()
	if session.offers() != nil || !strings.Contains(said, "rtly editor trust") ||
		strings.Contains(said, "code action") {
		t.Error(said)
	}
}

//nolint:paralleltest // sets the environment
func TestAnOddFolderNameIsQuotedInTheEditor(t *testing.T) {
	session := newTrusting(t, `{}`)
	mark := string(rune(0x202e))
	session.project = filepath.Join(t.TempDir(), "a"+mark+"b")
	session.file = filepath.Join(session.project, "lib.rt")
	put(t, filepath.Join(session.project, "rtly.toml"), "")
	put(t, session.file, checkedSource)

	session.save()

	offers := session.offers()
	if len(offers) != 1 || strings.Contains(offers[0].Title, mark) {
		t.Fatal(offers)
	}

	err := session.command(t)
	if err != nil {
		t.Fatal(err)
	}

	said := session.said.String()
	if strings.Contains(said, mark) || !strings.Contains(said, "202eb") {
		t.Error(said)
	}
}

func TestTheCodeActionWarnsOfTheHomeFolder(t *testing.T) {
	session := newTrusting(t, `{}`)
	config := t.TempDir()

	for _, name := range []string{homeVariable, "USERPROFILE"} {
		t.Setenv(name, session.project)
	}

	t.Setenv("XDG_CONFIG_HOME", config)

	err := session.command(t)
	if err != nil || !strings.Contains(session.said.String(), "Warning: ") {
		t.Error(err, session.said.String())
	}
}
