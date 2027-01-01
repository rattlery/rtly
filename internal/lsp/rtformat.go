package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	formatTimeout = 30 * time.Second
	ownerOnly     = 0o600
	crlf          = "\r\n"
)

// formatText lays out the text of one .rt file.
type formatText func(ctx context.Context, text string) (string, error)

var (
	errNoFormatted    = errors.New("the formatter gave nothing back")
	errChangedLiteral = errors.New("format: rattle-fmt would change a string or a character")
)

// rtFormatter formats .rt files with the formatter that the project has.
type rtFormatter struct {
	server *Server
	find   func(dir string) (formatText, bool)
}

func registerFormat(server *Server) {
	server.format = &rtFormatter{server: server, find: findFormatter}
	server.Requests[methodFormat] = server.format.answer
	server.Capabilities["documentFormattingProvider"] = true
}

// findFormatter is cargo rattle fmt in a cargo rattle project, else the formatter on PATH or
// beside the user's own compiler.
func findFormatter(dir string) (formatText, bool) {
	if root, ok := goals.FoundationRoot(dir); ok && noFoundation() == "" {
		return cargoFormat(root), true
	}

	names := []string{"rattle_format"}

	compiler, _ := toolchain.OwnPrograms(os.Getenv("RATTLE_HOME"))
	if compiler != "" {
		names = append(names, filepath.Join(filepath.Dir(compiler), "rattle_format"))
	}

	for _, name := range names {
		program, err := exec.LookPath(name)
		if err == nil {
			return copyFormat(program), true
		}
	}

	program, err := exec.LookPath("rattle-fmt")
	if err != nil {
		return nil, false
	}

	return sameLiterals(copyFormat(program)), true
}

// sameLiterals leaves out a result that changes what a string or a character says, as the
// third-party rattle-fmt does to '{'.
func sameLiterals(run formatText) formatText {
	return func(ctx context.Context, text string) (string, error) {
		out, err := run(ctx, text)
		if err == nil && !slices.Equal(ide.Literals(text), ide.Literals(out)) {
			return "", errChangedLiteral
		}

		return out, err
	}
}

// cargoFormat gives the text to cargo rattle, which keeps its line ends.
func cargoFormat(root string) formatText {
	return func(ctx context.Context, text string) (string, error) {
		cmd := exec.CommandContext(ctx, "cargo", "rattle", "fmt", "--stdin")
		cmd.Dir = root
		cmd.Stdin = strings.NewReader(text)

		out, err := formatted(cmd, "<stdin>: ")

		return string(out), err
	}
}

// copyFormat formats a copy, since the bare formatter rewrites the file it is given and does not
// keep CRLF.
func copyFormat(program string) formatText {
	return func(ctx context.Context, text string) (string, error) {
		dir, err := os.MkdirTemp("", "rtly-format-")
		if err != nil {
			return "", fmt.Errorf("format: %w", err)
		}

		defer os.RemoveAll(dir) //nolint:errcheck // a temporary folder

		path := filepath.Join(dir, "format.rt")

		err = os.WriteFile(path, []byte(strings.ReplaceAll(text, crlf, "\n")), ownerOnly)
		if err != nil {
			return "", fmt.Errorf("format: %w", err)
		}

		//nolint:gosec // the formatter that was found
		cmd := exec.CommandContext(ctx, program, path)
		cmd.Dir = dir

		_, err = formatted(cmd, path+": ")
		if err != nil {
			return "", err
		}

		out, err := os.ReadFile(path) //nolint:gosec // the copy made above
		if err != nil {
			return "", fmt.Errorf("format: %w", err)
		}

		if strings.Contains(text, crlf) {
			return strings.ReplaceAll(string(out), "\n", crlf), nil
		}

		return string(out), nil
	}
}

// formatted runs a formatter and leaves its name for the text out of what it says.
func formatted(cmd *exec.Cmd, name string) ([]byte, error) {
	cmd.WaitDelay = pipeWait

	noWindow(cmd)
	ownGroup(cmd)

	var said bytes.Buffer

	cmd.Stderr = &said

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf(
			"format: %w: %s",
			err,
			strings.TrimSpace(strings.ReplaceAll(said.String(), name, "")),
		)
	}

	return out, nil
}

// null answers that there is nothing to change.
func null() json.RawMessage { return json.RawMessage("null") }

// wanted is the document to format and its formatter, where one may and can run.
func (f *rtFormatter) wanted(
	ctx context.Context,
	raw json.RawMessage,
) (Document, formatText, bool) {
	var named asked

	none := Document{URI: "", Path: "", Text: "", Version: 0}
	if json.Unmarshal(raw, &named) != nil {
		return none, nil, false
	}

	doc, open := f.server.Document(ctx, named.TextDocument.URI)
	if !open || langOf(doc.Path) != LanguageRattle {
		return none, nil, false
	}

	dir, known := f.server.ProjectDir(doc.URI)
	if !known || f.server.silenced(Look, LanguageRattle) || !f.server.trustsDocument(doc.URI) ||
		pkgdir.Strange(dir, "rtly.toml") != "" {
		return none, nil, false
	}

	run, found := f.find(dir)

	return doc, run, found
}

// answer is the edits that format a .rt document, or null.
func (f *rtFormatter) answer(ctx context.Context, raw json.RawMessage) (any, error) {
	doc, run, found := f.wanted(ctx, raw)
	if !found {
		return null(), nil
	}

	limit, done := context.WithTimeout(ctx, formatTimeout)
	defer done()

	out, err := run(limit, doc.Text)
	if err == nil && out == "" && doc.Text != "" {
		err = errNoFormatted
	}

	if err != nil {
		f.server.Notify(methodShowMessage, shownMessage{Type: logWarning, Message: err.Error()})

		return null(), nil
	}

	if out == doc.Text {
		return []TextEdit{}, nil
	}

	whole := Range{
		Start: Position{Line: 0, Character: 0},
		End:   doc.Position(len(doc.Text), f.server.Encoding()),
	}

	return []TextEdit{{Range: whole, NewText: out}}, nil
}
