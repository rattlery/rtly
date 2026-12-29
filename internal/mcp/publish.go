package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/login"
)

const flagJSON = "--json"

const (
	maxChanges = 10
	cmdInit    = "init"
)

var (
	errConfirm = errors.New("nothing was uploaded: confirm does not match")
	errUnread  = errors.New("nothing was uploaded")
)

type initIn struct {
	Dir         string   `json:"dir,omitempty"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	License     string   `json:"license,omitempty"`
	Toolchain   string   `json:"toolchain,omitempty"`
	CI          string   `json:"ci,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
}

type publishIn struct {
	Dir     string `json:"dir,omitempty"`
	Confirm string `json:"confirm,omitempty"`
	All     bool   `json:"all,omitempty"`
}

func (s *Server) call(
	ctx context.Context,
	dir string,
	args ...string,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	out, code := s.backend(ctx, dir, dirOrDot(dir), args)
	res := text(out)
	res.IsError = code != 0

	return res, nil, nil
}

func (s *Server) initProject(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input initIn, //nolint:gocritic // the SDK passes the input by value
) (*sdk.CallToolResult, any, error) {
	args := []string{cmdInit}

	for _, field := range [][2]string{
		{"--name", input.Name},
		{"--version", input.Version},
		{"--description", input.Description},
		{"--license", input.License},
		{"--keywords", strings.Join(input.Keywords, ",")},
		{"--toolchain", input.Toolchain},
	} {
		if field[1] != "" {
			args = append(args, field[0], field[1])
		}
	}

	switch input.CI {
	case "write":
		args = append(args, "--ci")
	case "update":
		args = append(args, "--update-ci")
	default:
	}

	return s.call(ctx, input.Dir, args...)
}

func (s *Server) claims(
	ctx context.Context, _ *sdk.CallToolRequest, input dirIn,
) (*sdk.CallToolResult, any, error) {
	return s.call(ctx, input.Dir, "claims", flagJSON)
}

func (s *Server) publish(
	ctx context.Context, _ *sdk.CallToolRequest, input publishIn,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	publish, where, err := publishArgs(input)
	if err != nil {
		return failure(err)
	}

	out, code := s.backend(
		ctx,
		input.Dir,
		where,
		slices.Concat(publish, []string{flagDryRun, flagJSON}),
	)
	found := toPublish(out)
	want := wouldPublish(found)

	if input.Confirm == "" {
		s.keepListed(where, found)

		res := text(out)
		res.IsError = code != 0

		return res, nil, nil
	}

	if want == "" {
		return failure(fmt.Errorf("%w: %s", errUnread, out))
	}

	if sortedList(input.Confirm) != want {
		return failure(fmt.Errorf("%w %q. The dry run gave:\n%s", errConfirm, want, out))
	}

	if res := s.loginNeeded(ctx, input.Dir); res != nil {
		return res, nil, nil
	}

	note := s.changedSince(where, found)
	res, extra, err := s.call(ctx, where,
		slices.Concat(publish, []string{"--yes", "--confirm", input.Confirm, flagJSON})...)

	if note != "" && res != nil {
		res.Content = append(res.Content, &sdk.TextContent{Text: note, Meta: nil, Annotations: nil})
	}

	return res, extra, err
}

// publishArgs returns the publish command and the folder to run it in.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func publishArgs(input publishIn) ([]string, string, error) {
	publish, where := []string{"publish"}, dirOrDot(input.Dir)
	if !input.All {
		return publish, where, nil
	}

	publish = append(publish, "--all")

	// Run inside dir, publish --all would climb to the top of the repository.
	if where == "." {
		return publish, where, nil
	}

	if strings.HasPrefix(where, "-") {
		return nil, "", fmt.Errorf("%w: %q", errBadArg, where)
	}

	return append(publish, where), ".", nil
}

// loginNeeded stops a publish that would wait for a GitHub code nobody can see.
func (s *Server) loginNeeded(ctx context.Context, dir string) *sdk.CallToolResult {
	if login.InCI(os.Getenv) {
		return nil
	}

	who, failed := s.Backend.Run(ctx, dirOrDot(dir), []string{"whoami"})
	if failed == 0 {
		return nil
	}

	res := text(who + "Or call start_login, and give the user its address and code.\n")
	res.IsError = true

	return res
}

type dryFile struct {
	Path string `json:"path"`
}

type dryPackage struct {
	Name    string    `json:"name"`
	Version string    `json:"version"`
	Status  string    `json:"status"`
	Dir     string    `json:"dir"`
	Files   []dryFile `json:"files"`
}

func toPublish(reply string) []dryPackage {
	var seen struct {
		dryPackage

		Packages []dryPackage `json:"packages"`
	}

	if json.Unmarshal([]byte(reply), &seen) != nil {
		return nil
	}

	// A single dry run names its one package at the top.
	if seen.Name != "" {
		seen.Status = "to publish"
		seen.Packages = []dryPackage{seen.dryPackage}
	}

	return slices.DeleteFunc(seen.Packages, func(one dryPackage) bool {
		return one.Status != "to publish" || one.Name == ""
	})
}

// wouldPublish is every name@version a dry run says to publish, sorted and comma-separated.
func wouldPublish(found []dryPackage) string {
	specs := make([]string, 0, len(found))
	for _, one := range found {
		specs = append(specs, one.Name+"@"+one.Version)
	}

	return sortedList(strings.Join(specs, ","))
}

type fileSums map[string][sha256.Size]byte

func sumsOf(dir string, one *dryPackage) fileSums {
	folder := os.DirFS(filepath.Join(dir, one.Dir))
	sums := make(fileSums, len(one.Files))

	for _, file := range one.Files {
		data, err := fs.ReadFile(folder, file.Path)
		if err == nil {
			sums[file.Path] = sha256.Sum256(data)
		}
	}

	return sums
}

func (s *Server) keepListed(dir string, found []dryPackage) {
	for index := range found {
		s.listed.Store(found[index].Name, sumsOf(dir, &found[index]))
	}
}

func differences(folder string, before, now fileSums) []string {
	all := maps.Clone(before)
	maps.Copy(all, now)

	var changes []string

	for _, file := range slices.Sorted(maps.Keys(all)) {
		was, had := before[file]
		current, has := now[file]
		full := path.Join(folder, file)

		switch {
		case !had:
			changes = append(changes, "added "+full)
		case !has:
			changes = append(changes, "removed "+full)
		case was != current:
			changes = append(changes, "changed "+full)
		default:
		}
	}

	return changes
}

// changedSince names what differs from the files the last dry run of this session listed.
func (s *Server) changedSince(dir string, found []dryPackage) string {
	var changes []string

	for index := range found {
		kept, listed := s.listed.Load(found[index].Name)
		if !listed {
			continue
		}

		before, isSums := kept.(fileSums)
		if !isSums {
			continue
		}

		now := sumsOf(dir, &found[index])
		changes = append(changes, differences(found[index].Dir, before, now)...)
	}

	if len(changes) == 0 {
		return ""
	}

	if more := len(changes) - maxChanges; more > 0 {
		changes = append(changes[:maxChanges], fmt.Sprintf("and %d more", more))
	}

	return "\nNote: files changed since the last dry run: " + strings.Join(changes, ", ") + "."
}

func sortedList(list string) string {
	items := strings.Split(strings.ReplaceAll(list, " ", ""), ",")
	slices.Sort(items)

	return strings.Join(items, ",")
}
