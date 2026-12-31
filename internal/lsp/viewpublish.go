package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	cmdDryRun    = "rattlery.server.dryRun"
	cmdCIPreview = "rattlery.server.ciPreview"
	cmdCIWrite   = "rattlery.server.ciWrite"
)

// ciPreview is the pipeline rtly init --ci would write, shown before it does.
type ciPreview struct {
	File string `json:"file"`
	Text string `json:"text"`
}

// renderCI writes the pipeline for dir into an empty copy of its place and reads it back.
func renderCI(ctx context.Context, dir, release string) (ciPreview, error) {
	host := "github"
	if strings.HasPrefix(initman.Repository(ctx, dir), "gitlab.com/") {
		host = "gitlab"
	}

	target, err := initman.CIFile(dir, host)
	if err != nil {
		return ciPreview{}, err //nolint:wrapcheck // worded by initman
	}

	sub, err := filepath.Rel(target.Root, dir)
	if err != nil {
		return ciPreview{}, fmt.Errorf("preview: %w", err)
	}

	empty, err := os.MkdirTemp("", "rtly-ci-")
	if err != nil {
		return ciPreview{}, fmt.Errorf("preview: %w", err)
	}

	defer func() { _ = os.RemoveAll(empty) }() //nolint:errcheck // a temp folder

	err = os.MkdirAll(filepath.Join(empty, ".git"), swap.DirPerm)
	if err == nil {
		err = os.MkdirAll(filepath.Join(empty, sub), swap.DirPerm)
	}

	if err != nil {
		return ciPreview{}, fmt.Errorf("preview: %w", err)
	}

	_, err = initman.WriteCI(filepath.Join(empty, sub), host, strings.TrimPrefix(release, "v"))
	if err != nil {
		return ciPreview{}, err //nolint:wrapcheck // worded by initman
	}

	text, err := os.ReadFile(filepath.Join(empty, target.File)) //nolint:gosec // our temp folder
	if err != nil {
		return ciPreview{}, fmt.Errorf("preview: %w", err)
	}

	return ciPreview{File: filepath.ToSlash(target.File), Text: string(text)}, nil
}

func (p *project) previewCI(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	preview, err := renderCI(ctx, dir, p.server.version)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	p.mu.Lock()
	p.ci[dir] = preview
	p.mu.Unlock()
	p.changed("publish")

	return preview, nil
}

func (p *project) writeCI(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	said, err := p.say(ctx, dir, "init", "--ci")
	if err != nil {
		return nil, err
	}

	p.changed("publish")

	return projectSaid{Lines: strings.Split(strings.TrimSpace(said), "\n")}, nil
}

func (p *project) dryRun(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	reply, err := p.server.Child.Run(ctx, dir, "publish", "--dry-run")
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	p.dry[dir] = reply
	p.mu.Unlock()
	p.changed("publish")

	return reply, nil
}

type dryReply struct {
	Error   *dryError `json:"error"`
	Name    string    `json:"name"`
	Version string    `json:"version"`
	//nolint:tagliatelle // rtly's own wire name
	Note     string    `json:"claims_note"`
	Warnings []string  `json:"warnings"`
	Files    []dryFile `json:"files"`
	Claims   int       `json:"claims"`
}

type dryError struct {
	Message string `json:"message"`
	Fix     string `json:"fix"`
}

type dryFile struct {
	Path string `json:"path"`
	Size int    `json:"size"`
}

func countedNode(id, label string, lines []string) Node {
	node := row(id, label, strconv.Itoa(len(lines)))

	for index, line := range lines {
		node.Children = append(node.Children, row(id+"/"+strconv.Itoa(index), line, ""))
	}

	return node
}

func dryNodes(raw json.RawMessage) []Node {
	var reply dryReply

	if json.Unmarshal(raw, &reply) != nil {
		return nil
	}

	files := make([]string, 0, len(reply.Files))
	for _, file := range reply.Files {
		files = append(files, fmt.Sprintf("%s (%d bytes)", file.Path, file.Size))
	}

	var problems []string
	if reply.Error != nil {
		problems = append(problems, strings.TrimSpace(reply.Error.Message+" "+reply.Error.Fix))
	}

	nodes := []Node{
		row("package", strings.TrimSpace(reply.Name+" "+reply.Version), ""),
		countedNode("files", "Files", files),
	}

	if reply.Error == nil {
		nodes = append(nodes, claimsNode(&reply))
	}

	return append(nodes,
		countedNode("problems", "Problems", problems),
		countedNode("warnings", "Warnings", reply.Warnings),
	)
}

// claimsNode reads the reply as the command line words it: rtly sends a count only above 0, and
// a note unless the version claims nothing.
func claimsNode(reply *dryReply) Node {
	said := "none, this version claims no proofs"

	switch {
	case reply.Claims > 0:
		said = strconv.Itoa(reply.Claims) + " stated in the source"
	case reply.Note != "":
		said = "known only after the build"
	default:
	}

	node := row("claims", "Claims", said)
	node.Tip = reply.Note

	return node
}

func (p *project) publishView(_ context.Context, ask ViewAsk) (Page, error) {
	dir, err := p.viewFolder(ask.URI)
	if err != nil {
		return pageOf("Publish", "Open a folder first."), nil //nolint:nilerr // said
	}

	here := argsOf(fileURI(dir))

	p.mu.Lock()
	raw, preview := p.dry[dir], p.ci[dir]
	p.mu.Unlock()

	dry := row("dry", "Dry run", "sends nothing", projectAct("Run", cmdDryRun, "", here))
	dry.Children = dryNodes(raw)
	pipeline := row("ci", "Set up publishing from CI", "",
		projectAct("Show the workflow", cmdCIPreview, "", here))
	page := pageOf("Publish", "", dry, pipeline)

	if preview.Text != "" {
		page.Nodes[1].Acts = append(page.Nodes[1].Acts, projectAct(
			"Set it up", cmdCIWrite,
			"Run rtly init --ci? It writes rattlery.json and "+preview.File+".", here,
		))
		page.Markdown = preview.File + "\n\n~~~~yaml\n" + preview.Text + "~~~~\n"
	}

	// A machine that cannot build proofs publishes from CI, so that comes first.
	if !p.can(here.Folder).Linux {
		page.Nodes = []Node{page.Nodes[1], page.Nodes[0]}
		page.Nodes[0].Detail = "publishes proved packages from any machine"
	}

	return page, nil
}
