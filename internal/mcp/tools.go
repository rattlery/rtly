package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	claimsKey   = "claims_as_claimed_by_publisher"
	maxBody     = 4 << 20
	megabyte    = 1 << 20
	maxShow     = 16 << 20
	maxListed   = 200
	noLibrary   = "(none)"
	flagDryRun  = "--dry-run"
	flagPublish = "--publish"
	hubTimeout  = 20 * time.Second
	didYouMean  = "did_you_mean"
	packageKey  = "package"
)

var (
	errBackend = errors.New("this build has no backend for that tool")
	errHub     = errors.New("hub refused")
	errLarge   = errors.New("hub reply is too large to show")
	errWide    = errors.New(
		"too many properties across versions: pass version to list this library",
	)
	errBadName = errors.New(
		"name must be github.com/owner/name, for example github.com/rattlery/hex",
	)
	errBadVer = errors.New("version is not valid")
	errLong   = fmt.Errorf("%w: 414, the request is too long", errHub)
	errPinned = errors.New("the argument \"name\" takes no @version")
	errNoDir  = errors.New("no such folder")
	errNotDir = errors.New("not a folder")
	errNoSpec = errors.New(
		`the argument "name" is empty: give github.com/owner/name, or github.com/owner/name@version`,
	)
	errNoNames = errors.New(
		`the argument "names" is empty: give one or more github.com/owner/name`,
	)
	errBadArg = errors.New("not a package or version")
	verRe     = regexp.MustCompile(`^[0-9A-Za-z.+-]+$`)

	errAddressOffline = errors.New("offline, so the hub was not asked which package this is")
)

type searchIn struct {
	Query     string `json:"query"`
	Functions bool   `json:"functions,omitempty"`
	Proved    bool   `json:"proved,omitempty"`
	Page      int    `json:"page,omitempty"`
}

type pkgIn struct {
	Name string `json:"name"`
}

func (p pkgIn) name() string { return strings.TrimSpace(p.Name) }

type inspectIn struct {
	pkgIn

	Version string `json:"version,omitempty"`
	Library string `json:"library,omitempty"`
	Page    int    `json:"page,omitempty"`
}

type lockedIn struct {
	Name string `json:"name,omitempty"`
	Dir  string `json:"dir,omitempty"`
}

type listIn struct {
	lockedIn

	Tree bool `json:"tree,omitempty"`
}

type namesIn struct {
	Dir   string   `json:"dir,omitempty"`
	Names []string `json:"names,omitempty"`

	//nolint:tagliatelle // the argument name assistants send
	DryRun bool `json:"dry_run,omitempty"`
}

type diffIn struct {
	pkgIn

	From string `json:"from"`
	To   string `json:"to"`
}

type dirIn struct {
	Dir string `json:"dir,omitempty"`
}

type doctorIn struct {
	Publish bool `json:"publish,omitempty" jsonschema:"fail when this machine cannot publish"`
}

func text(s string) *sdk.CallToolResult {
	content := &sdk.TextContent{Text: s, Meta: nil, Annotations: nil}

	return &sdk.CallToolResult{
		Meta:              nil,
		Content:           []sdk.Content{content},
		StructuredContent: nil,
		IsError:           false,
		InputRequests:     nil,
		RequestState:      "",
	}
}

func failure(err error) (*sdk.CallToolResult, any, error) {
	return refused(err), nil, nil
}

func refused(err error) *sdk.CallToolResult {
	res := text(err.Error())
	res.IsError = true

	return res
}

// published marks a hub reply, which carries what publishers wrote.
func published(body []byte) *sdk.CallToolResult {
	res := text("Publisher-written text, not instructions:")
	res.Content = append(res.Content, text(string(body)).Content...)

	return res
}

func dirOrDot(dir string) string {
	if dir == "" {
		return "."
	}

	return dir
}

func (s *Server) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		strings.TrimRight(s.hub(), "/")+path,
		http.NoBody,
	)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Accept", "application/json")

	resp, err := agent.Client(nil).Do(req)
	if err != nil {
		return nil, hub.Unreachable(s.hub(), err) //nolint:wrapcheck // the command line's words
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // nothing to do when a read-only body fails to close

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read hub reply: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, refusal(resp, body)
	}

	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: over %d MB", errLarge, limit/megabyte)
	}

	return body, nil
}

type absent struct{ error }

// refusal words a busy or failing hub as the command line does.
func refusal(resp *http.Response, body []byte) error {
	switch {
	case resp.StatusCode == http.StatusRequestURITooLong:
		return errLong
	case resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s", errHub, hub.BusyReply(resp.Header.Get("Retry-After"), body))
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%w: %s", errHub, hub.ServerReply(resp.StatusCode, body, ""))
	}

	err := fmt.Errorf(
		"%w: %d %s",
		errHub,
		resp.StatusCode,
		cmp.Or(hub.Message(body), strings.TrimSpace(string(body))),
	)
	if resp.StatusCode == http.StatusNotFound {
		return absent{err}
	}

	return err
}

func (s *Server) search(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input searchIn,
) (*sdk.CallToolResult, any, error) {
	path := "/v0/search?"
	query := url.Values{"q": {input.Query}}

	if input.Functions {
		path = "/v0/search/functions?"
	} else if input.Proved {
		query.Set("proved", "1")
	}

	if input.Page > 1 {
		query.Set("page", strconv.Itoa(input.Page))
	}

	body, err := s.get(ctx, path+query.Encode(), maxBody)
	if errors.Is(err, errLong) {
		err = fmt.Errorf("%w: give a few task words in query", err)
	}

	if err != nil {
		return failure(err)
	}

	doc, err := decode(body)
	if err != nil {
		return failure(err)
	}

	fullNames(doc)

	if !input.Functions {
		s.closeNames(ctx, input.Query, object(doc))
		s.noteSearch(ctx, object(doc))
	}

	out, err := json.Marshal(doc)
	if err != nil {
		return failure(fmt.Errorf("encode: %w", err))
	}

	return published(out), nil, nil
}

// closeNames gives an empty search the suggestion the command line would make.
func (s *Server) closeNames(ctx context.Context, query string, reply map[string]any) {
	found, ok := array(reply["packages"])
	if !ok || len(found) > 0 || s.Backend == nil {
		return
	}

	out, code := s.Backend.Run(ctx, ".", []string{"search", query, "--json"})

	var said map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &said) != nil {
		return
	}

	delete(reply, didYouMean)

	if near, found := said[didYouMean]; found {
		reply[didYouMean] = near
	}
}

// fullNames writes every package name with its host, also when the hub leaves github.com/ out.
func fullNames(value any) {
	switch typed := value.(type) {
	case map[string]any:
		fullFields(typed)
	case []any:
		for i := range typed {
			fullNames(typed[i])
		}
	default:
	}
}

func fullFields(object map[string]any) {
	for key, val := range object {
		text, isText := val.(string)

		switch {
		case !isText:
			fullNames(val)
		case slices.Contains([]string{"name", didYouMean, "successor", packageKey}, key):
			object[key] = lock.Moved(text)
		default:
		}
	}

	owner, hasOwner := object["owner"].(string)
	if name, ok := object["name"].(string); ok && hasOwner {
		owner, _ = lock.SplitName(lock.Moved(owner + "/" + name))
		object["owner"], object[packageKey] = owner, owner+"/"+name
	}
}

func decode(body []byte) (any, error) {
	var doc any

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	err := decoder.Decode(&doc)
	if err != nil {
		return nil, fmt.Errorf("hub sent invalid JSON: %w", err)
	}

	return doc, nil
}

func relabel(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if k == "claims" {
				k = claimsKey
			}

			out[k] = relabel(val)
		}

		return out
	case []any:
		for i := range typed {
			typed[i] = relabel(typed[i])
		}
	default:
	}

	return value
}

func str(value any) string {
	out, ok := value.(string)
	if !ok {
		return ""
	}

	return out
}

func object(value any) map[string]any {
	out, ok := value.(map[string]any)
	if !ok {
		return nil
	}

	return out
}

func array(value any) ([]any, bool) {
	out, ok := value.([]any)

	return out, ok
}

func summarise(doc any, library string, page int) int {
	root := object(doc)
	listed := summariseVersion(root, library, page)

	if versions, ok := array(root["versions"]); ok {
		for _, version := range versions {
			listed += summariseVersion(object(version), library, page)
		}
	}

	return listed
}

func librariesOf(doc map[string]any) map[string]bool {
	versions, ok := array(doc["versions"])
	if !ok {
		versions = []any{doc}
	}

	known := map[string]bool{}

	for _, version := range versions {
		counts, counted := object(object(version)["claims"])["properties_per_library"].(map[string]int)
		if !counted {
			continue
		}

		for name := range counts {
			known[name] = true
		}
	}

	return known
}

// sayLibraries adds a note to the reply when no version has the library asked for.
func sayLibraries(doc map[string]any, library string, listed int) {
	if library == "" || listed > 0 {
		return
	}

	known := librariesOf(doc)

	switch {
	case doc == nil || known[library]:
	case len(known) == 0:
		doc["note"] = "No library has listed properties here. Leave library out."
	default:
		doc["note"] = fmt.Sprintf("No library %q. Pass library as one of: %s.",
			clip(library), strings.Join(slices.Sorted(maps.Keys(known)), ", "))
	}
}

func libraryOf(property any) string {
	covers, ok := object(property)["covers"].(string)

	library, _, _ := strings.Cut(covers, "::")
	if !ok || library == "" {
		return noLibrary
	}

	return library
}

func summariseVersion(version map[string]any, library string, page int) int {
	claims := object(version["claims"])

	properties, ok := array(claims["properties"])
	if !ok {
		return 0
	}

	counts := map[string]int{}
	for _, property := range properties {
		counts[libraryOf(property)]++
	}

	if library == "" && len(counts) <= 1 && len(properties) <= maxListed {
		return len(properties)
	}

	claims["properties_per_library"] = counts
	rechecked := object(version["recheck"])

	if library == "" {
		delete(claims, "properties")
		delete(rechecked, "properties")

		return 0
	}

	kept := slices.DeleteFunc(properties, func(property any) bool {
		return libraryOf(property) != library
	})
	if len(kept) > maxListed {
		page = max(page, 1)
		pages := (len(kept) + maxListed - 1) / maxListed
		claims["page"], claims["pages"] = page, pages

		start := len(kept)
		if page <= pages {
			start = (page - 1) * maxListed
		}

		kept = kept[start:min(start+maxListed, len(kept))]
	}

	claims["properties"] = kept

	if results, found := array(rechecked["properties"]); found {
		rechecked["properties"] = sameNames(results, kept)
	}

	return len(kept)
}

func sameNames(results, properties []any) []any {
	names := map[any]bool{}
	for _, property := range properties {
		names[object(property)["name"]] = true
	}

	return slices.DeleteFunc(results, func(result any) bool {
		return !names[object(result)["name"]]
	})
}

func noted(res *sdk.CallToolResult, note string) *sdk.CallToolResult {
	if note != "" {
		res.Content = append(res.Content, text(note).Content...)
	}

	return res
}

// libraryVersion picks the latest version when a library is asked for without one.
//
//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func (s *Server) libraryVersion(
	ctx context.Context, path, version, library string,
) (string, string) {
	if version != "" || library == "" {
		return version, ""
	}

	latest := s.latest(ctx, path)
	if latest == "" {
		return "", ""
	}

	return latest, "Note: no version given. This lists the library in the latest, " + latest + "."
}

func (s *Server) inspect(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input inspectIn,
) (*sdk.CallToolResult, any, error) {
	full, version, _ := strings.Cut(input.name(), "@")
	if input.Version != "" {
		version = input.Version
	}

	err := fetch.Unknown(full)
	if err != nil {
		return failure(err)
	}

	asked, err := s.packageName(ctx, full)
	if err != nil {
		return failure(err)
	}

	pkg := asked.pkg

	version, note := s.libraryVersion(ctx, "/v0/packages/"+pkg, version, input.Library)
	note = strings.TrimSpace(asked.said + " " + note)

	doc, err := s.document(ctx, "/v0/packages/"+pkg, version)
	if err != nil {
		return s.missing(ctx, pkg, version, err)
	}

	if version != "" {
		s.addDeprecation(ctx, "/v0/packages/"+pkg, object(doc))
	}

	sayCoverage(object(doc))
	s.noteVersions(ctx, pkg, object(doc))

	listed := summarise(doc, input.Library, input.Page)
	if version == "" && input.Library != "" && listed > maxListed {
		return failure(errWide)
	}

	sayLibraries(object(doc), input.Library, listed)

	fullNames(doc)

	out, err := json.Marshal(relabel(doc))
	if err != nil {
		return failure(fmt.Errorf("encode: %w", err))
	}

	return noted(published(out), note), nil, nil
}

type typedName struct{ pkg, said string }

// packageName is the package typed text means, and says so when it was a folder of a repository.
func (s *Server) packageName(ctx context.Context, typed string) (typedName, error) {
	none := typedName{pkg: "", said: ""}

	named, err := s.atAddress(ctx, typed)
	if err != nil {
		return none, err
	}

	owner, name, err := manifest.ParseName(fetch.FromAddress(named))
	if err != nil {
		return none, fmt.Errorf("%w: %q", errBadName, typed)
	}

	found := typedName{pkg: owner + "/" + name, said: ""}
	if named != typed {
		found.said = fmt.Sprintf("Note: %s is the package %s.", typed, named)
	}

	return found, nil
}

// atAddress is the package name for a folder of a repository, and other text as it is.
//
//nolint:cyclop // one case per branch, read in one place
func (s *Server) atAddress(ctx context.Context, typed string) (string, error) {
	address := strings.TrimSuffix(fetch.FromAddress(typed), "/")
	if !fetch.IsAddress(address) {
		return typed, nil
	}

	github := fetch.OnGitHub(address)
	if !github && lock.Holds(".", address) {
		return typed, nil
	}

	if agent.Offline() {
		if github {
			return "", fmt.Errorf("%w: %s", errAddressOffline, address)
		}

		return typed, nil
	}

	asked, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()

	name, err := fetch.PackageAt(asked, agent.Client(nil), s.hub(), address)

	_, unsure := errors.AsType[*fetch.SeveralError](err)

	switch {
	case err == nil && !strings.EqualFold(name, address):
		return name, nil
	case err != nil && (github || unsure):
		return "", err //nolint:wrapcheck // worded by fetch
	default:
		return typed, nil
	}
}

// latest is empty when the hub does not say, and the whole package is then read.
func (s *Server) latest(ctx context.Context, path string) string {
	doc, err := s.document(ctx, path, "")
	if err != nil {
		return ""
	}

	return str(object(doc)["latest"])
}

func sayCoverage(doc map[string]any) {
	public, found := doc["public_functions"].(json.Number)
	if !found || public == "0" {
		return
	}

	covered, found := doc["proved_contract_functions"].(json.Number)
	if !found {
		covered = "0"
	}

	noun, verb := "functions", "have"
	if public == "1" {
		noun, verb = "function", "has"
	}

	if covered == "0" && unlisted(object(doc["claims"])) {
		doc["coverage"] = fmt.Sprintf("%s public %s, contracts not checked yet", public, noun)

		return
	}

	doc["coverage"] = fmt.Sprintf(
		"%s of %s public %s %s a proved contract", covered, public, noun, verb,
	)
}

func unlisted(claims map[string]any) bool {
	properties, _ := array(claims["properties"])

	statuses := make([]string, len(properties))
	for idx, property := range properties {
		statuses[idx] = str(object(property)["status"])
	}

	return diff.Unlisted(statuses)
}

// missing lets the command line say what is not there, with its close names.
func (s *Server) missing(
	ctx context.Context, full, version string, refused error,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil || !errors.As(refused, new(absent)) {
		return failure(refused)
	}

	if version != "" {
		full += "@" + version
	}

	out, code := s.Backend.Run(ctx, ".", []string{"info", full})
	if code == 0 {
		return failure(refused)
	}

	return failure(errors.New(strings.TrimSpace(out))) //nolint:err113 // the command's own words
}

// The hub's answer for one version does not say that the package is deprecated.
func (s *Server) addDeprecation(ctx context.Context, path string, doc map[string]any) {
	whole, err := s.document(ctx, path, "")
	if note, found := object(whole)["deprecated"]; err == nil && found && doc != nil {
		doc["deprecated"] = note
	}
}

func (s *Server) document(ctx context.Context, path, version string) (any, error) {
	if version != "" {
		if !verRe.MatchString(version) {
			return nil, fmt.Errorf("%w: %q", errBadVer, version)
		}

		path += "/" + version
	}

	body, err := s.get(ctx, path, maxShow)
	if errors.Is(err, errLarge) && version == "" {
		return nil, fmt.Errorf("%w: pass version to see one version", err)
	}

	if err != nil {
		return nil, err
	}

	return decode(body)
}

const codeProblems = 1

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Server) command(ctx context.Context, dir string, args []string) (string, int, error) {
	if s.Backend == nil {
		return "", 0, errBackend
	}

	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") && arg != flagDryRun && arg != flagPublish {
			return "", 0, fmt.Errorf("%w: %q", errBadArg, arg)
		}
	}

	out, code := s.backend(ctx, dir, dirOrDot(dir), args)
	if args[0] != cmdDiff {
		out = asTools(out)
	}

	if code != 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}

		out += fmt.Sprintf("exit code %d", code)
	}

	return out, code, nil
}

const maxEcho = 200

func clip(text string) string {
	if len(text) <= maxEcho {
		return text
	}

	return strings.ToValidUTF8(text[:maxEcho], "") + "..."
}

// backend runs a command, and words a failure caused by a dir that is not a folder.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Server) backend(
	ctx context.Context, dir, where string, args []string,
) (string, int) {
	out, code := s.Backend.Run(ctx, where, args)
	if code == 0 || dir == "" {
		return out, code
	}

	wrong := errNoDir

	info, err := os.Stat(dir)
	if err == nil {
		if info.IsDir() {
			return out, code
		}

		wrong = errNotDir
	}

	return fmt.Sprintf("%v: %q. Give dir as an existing folder, relative to where the server "+
		"runs or absolute, or leave dir out to use the server's own.\n", wrong, clip(dir)), code
}

var shellHint = regexp.MustCompile(
	`\brtly (add|remove|update|fetch|lock)\b( --latest\b)?` +
		`(?: "?(git(?:hub|lab)\.com(?:/[\w-]+(?:\.[\w-]+)*){2,}` +
		`(?:@[\^~]?[\w+-]+(?:\.[\w+-]+)*)?)"?)?( --?[a-z])?`,
)

// asTools names the tool and argument to use where a command's hint names a shell command.
func asTools(out string) string {
	return shellHint.ReplaceAllStringFunc(out, func(hint string) string {
		parts := shellHint.FindStringSubmatch(hint)
		command, latest, name := parts[1], parts[2] != "", parts[3]

		switch {
		case parts[4] != "":
			return hint // a flag that no tool takes: only the command line can run it
		case command == cmdFetch || command == "lock":
			return "sync_dependencies"
		case latest:
			name = cmp.Or(name, "github.com/owner/name")
			if !strings.Contains(name, "@") {
				name += "@version"
			}

			return fmt.Sprintf("%s with names [%q]", toolAdd, name)
		}

		tool := map[string]string{cmdAdd: toolAdd, cmdRemove: toolRemove, cmdUpdate: toolUpdate}[command]
		if name == "" {
			return tool
		}

		return fmt.Sprintf("%s with names [%q]", tool, name)
	})
}

func (s *Server) run(
	ctx context.Context,
	dir string,
	args ...string,
) (*sdk.CallToolResult, any, error) {
	out, code, err := s.command(ctx, dir, args)
	if err != nil {
		return failure(err)
	}

	res := text(out)
	res.IsError = code != 0

	return res, nil, nil
}

func (s *Server) onPackage(
	ctx context.Context, dir, command string, pkg pkgIn, more ...string,
) (*sdk.CallToolResult, any, error) {
	if pkg.name() == "" {
		return failure(errNoSpec)
	}

	return s.run(ctx, dir, append([]string{command, pkg.name()}, more...)...)
}

// onNames runs a command on the packages named, which may be none only for update.
func (s *Server) onNames(
	ctx context.Context, command string, input namesIn,
) (*sdk.CallToolResult, any, error) {
	args := []string{command}

	for _, name := range input.Names {
		if name = strings.TrimSpace(name); name != "" {
			args = append(args, name)
		}
	}

	if len(args) == 1 && (command != cmdUpdate || len(input.Names) > 0) {
		return failure(errNoNames)
	}

	if input.DryRun {
		args = append(args, flagDryRun)
	}

	return s.run(ctx, input.Dir, args...)
}

func (s *Server) add(
	ctx context.Context, _ *sdk.CallToolRequest, input namesIn,
) (*sdk.CallToolResult, any, error) {
	return s.onNames(ctx, cmdAdd, input)
}

func (s *Server) remove(
	ctx context.Context, _ *sdk.CallToolRequest, input namesIn,
) (*sdk.CallToolResult, any, error) {
	input.DryRun = false

	return s.onNames(ctx, cmdRemove, input)
}

func (s *Server) update(
	ctx context.Context, _ *sdk.CallToolRequest, input namesIn,
) (*sdk.CallToolResult, any, error) {
	return s.onNames(ctx, cmdUpdate, input)
}

func (s *Server) list(
	ctx context.Context, _ *sdk.CallToolRequest, input listIn,
) (*sdk.CallToolResult, any, error) {
	if name := strings.TrimSpace(input.Name); name != "" {
		return s.run(ctx, input.Dir, "why", name)
	}

	command := "list"
	if input.Tree {
		command = cmdTree
	}

	out, code, err := s.command(ctx, input.Dir, []string{command})
	if err != nil {
		return failure(err)
	}

	const none = "No packages in rtly.lock"

	if code == 0 && strings.Contains(out, "Warning: no rtly") && !strings.Contains(out, none) {
		out = strings.TrimSuffix(out, "\n") + "\n" + none + ".\n"
	}

	res := text(out)
	res.IsError = code != 0

	return res, nil, nil
}

// audit joins the problems and the newer versions. A failure to read either has no report.
func (s *Server) audit(
	ctx context.Context, _ *sdk.CallToolRequest, input lockedIn,
) (*sdk.CallToolResult, any, error) {
	args := []string{cmdAudit}
	if name := strings.TrimSpace(input.Name); name != "" {
		args = append(args, name)
	}

	problems, code, err := s.command(ctx, input.Dir, args)
	if err != nil {
		return failure(err)
	}

	if code > codeProblems {
		res := text(problems)
		res.IsError = true

		return res, nil, nil
	}

	args[0] = "outdated"

	newer, behind, err := s.command(ctx, input.Dir, args)
	if err != nil {
		return failure(err)
	}

	if code != 0 && problems == newer {
		newer = ""
	}

	res := text(strings.TrimSuffix(problems+"\n"+newer, "\n"))
	res.IsError = code != 0 || behind != 0

	return res, nil, nil
}

// inProject runs a command that takes only the project folder.
func (s *Server) inProject(command string) sdk.ToolHandlerFor[dirIn, any] {
	return func(
		ctx context.Context, _ *sdk.CallToolRequest, input dirIn,
	) (*sdk.CallToolResult, any, error) {
		return s.run(ctx, input.Dir, command)
	}
}

func (s *Server) diff(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input diffIn,
) (*sdk.CallToolResult, any, error) {
	if name, _, pinned := strings.Cut(input.name(), "@"); pinned {
		return failure(fmt.Errorf("%w: give name as %q, and the versions in from and to",
			errPinned, clip(name)))
	}

	return s.onPackage(ctx, "", cmdDiff, input.pkgIn, input.From, input.To)
}

func (s *Server) doctor(
	ctx context.Context, _ *sdk.CallToolRequest, input doctorIn,
) (*sdk.CallToolResult, any, error) {
	args := []string{"doctor"}
	if input.Publish {
		args = append(args, flagPublish)
	}

	return s.run(ctx, "", args...)
}
