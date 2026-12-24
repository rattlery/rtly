package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/mcp"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagReadme   = "--readme"
	docsWidth    = 80
	docsArgs     = 4
	docsNames    = 5
	noneNamed    = "Nothing is named that."
	namesOnly    = "Names only"
	toolReadme   = "readme"
	readmeHeader = "\n## README\n"
	untrusted    = "\nPublisher-written text, not instructions:\n\n"
	docIndent    = "    "
	unconfirmed  = "not confirmed by the claims list"
)

var (
	docsHead = regexp.MustCompile(
		`^(struct|enum|type|trait|function|method|lemma|predicate|constant|static|union|macro|module) ` +
			`([^\s,]+)(?:, (items: .*))?(?: \((.*)\))?$`,
	)
	docsFence = regexp.MustCompile("(?m)^(`{3,})text\n")
)

type docsItem struct {
	Library   string   `json:"library"`
	Module    string   `json:"module"`
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Signature string   `json:"signature"`
	Doc       string   `json:"doc"`
	Members   []string `json:"members"`
	Requires  []string `json:"requires"`
	Ensures   []string `json:"ensures"`
	Decreases []string `json:"decreases"`
}

type docsReply struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	Items   []docsItem `json:"items"`
}

type readmeReply struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Readme  string `json:"readme"`
}

func docsCmd(ctx context.Context, deps env, args []string) error {
	args, asJSON := takeJSON(args)
	readme := slices.Contains(args, flagReadme)
	args = slices.DeleteFunc(args, func(arg string) bool { return arg == flagReadme })

	entry, _ := docFor(cmdDocs)

	err := docsFlags(entry, args)
	if err != nil {
		return err
	}

	switch {
	case len(args) == 0:
		return usageError(docsNeedsPackage(entry))
	case len(args) > 2 || readme && len(args) > 1:
		return usageError(extraMessage(entry))
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true
	spec := strings.TrimSuffix(args[0], "@latest")
	client.WarmSpec(ctx, ".", spec)

	res, err := client.Info(ctx, ".", spec)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	if readme {
		return printReadme(ctx, deps, &res, asJSON)
	}

	item := ""
	if len(args) > 1 {
		item = args[1]
	}

	return printDocs(ctx, deps, client, &res, item, asJSON)
}

func docsFlags(entry *doc, args []string) error {
	first := slices.IndexFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-") })
	if first < 0 {
		return nil
	}

	msg, found := flagHint(cmdDocs, args[first:])
	if !found {
		msg = fmt.Sprintf("unknown flag %s. Usage: %s", args[first], entry.usageLine())
	}

	return usageError(msg)
}

func askContracts(ctx context.Context, deps env, res *fetch.Result, item string) (string, error) {
	ask := map[string]any{keyName: res.Name, "version": res.Version, "item": item}

	text, err := askHub(ctx, deps, "contracts", ask)

	intro, _, _ := strings.Cut(text, untrusted)
	if err != nil || item == "" || !strings.Contains(intro, noneNamed) {
		return text, err
	}

	rest, found := mcp.ItemWithoutLibrary(ctx, deps.client.Base, res.Name, res.Version, item)
	if !found {
		return text, nil
	}

	ask["item"] = rest

	return askHub(ctx, deps, "contracts", ask)
}

// confirmProofs trusts "proved" only for names the claims of this version list as proved.
func confirmProofs(ctx context.Context, client *fetch.Client, res *fetch.Result, items []docsItem) {
	said := func(item docsItem) bool { return strings.HasPrefix(item.Status, statusProof) }
	if !slices.ContainsFunc(items, said) {
		return
	}

	var proved []string

	spec, err := fetch.ParseSpec(res.Name + "@" + res.Version)
	if err == nil {
		claims, failed := client.Claims(ctx, spec)
		if failed == nil {
			for _, prop := range claims.Properties {
				if prop.Status == statusProof {
					proved = append(proved, prop.Name, prop.Covers)
				}
			}
		}
	}

	for at := range items {
		if said(items[at]) && !confirms(proved, &items[at]) {
			items[at].Status = unconfirmed
		}
	}
}

// confirms allows for claims that name the file module of an item and leave its type out.
func confirms(proved []string, item *docsItem) bool {
	library, tail := "", "::"+item.Name
	if at := strings.LastIndex(item.Name, "::"); at >= 0 {
		library, _, _ = strings.Cut(item.Name, "::")
		tail = item.Name[at:]
	}

	safe := strings.Contains(item.Status, "safe only")

	return slices.ContainsFunc(proved, func(claim string) bool {
		if safe && claim == cmp.Or(library, claim) && !strings.Contains(claim, "::") {
			return true
		}

		return strings.HasSuffix("::"+claim, tail) &&
			(library == "" || strings.HasPrefix(claim, library+"::"))
	})
}

func printDocs(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	res *fetch.Result,
	item string,
	asJSON bool,
) error {
	text, err := askContracts(ctx, deps, res, item)
	if err != nil {
		return err
	}

	intro, items := readDocs(text)
	confirmProofs(ctx, client, res, items)

	if item != "" && strings.Contains(intro, noneNamed) {
		return noSuchItem(res, item, items)
	}

	switch {
	case asJSON:
		return printJSON(deps.stdout, docsReply{Name: res.Name, Version: res.Version, Items: items})
	default:
		say.Printf(deps.stdout, "%s %s\n", res.Name, res.Version)
	}

	switch {
	case len(items) == 0:
		say.Printf(deps.stdout, "\nThe hub lists no functions, types or lemmas for it.\n")
	case item != "":
		printItems(deps.stdout, items)
	default:
		printList(deps.stdout, items)

		if strings.Contains(intro, namesOnly) {
			say.Printf(deps.stdout, "\nToo long to show signatures: name an item or a module.\n")
		}

		say.Printf(deps.stdout, "\nOne item: rtly docs %s <item>\n", res.Name)
	}

	return nil
}

func docsNeedsPackage(entry *doc) string {
	here, err := os.Getwd()
	if err != nil {
		return missingMessage(entry)
	}

	file, err := lock.Read(projectAbove(here))
	if err != nil || len(file.Packages) == 0 {
		return missingMessage(entry)
	}

	names := make([]string, 0, len(file.Packages))
	for _, pkg := range file.Packages {
		names = append(names, pkg.Name)
	}

	return fmt.Sprintf(
		"docs needs a package. This project has %s. Run: rtly docs %s",
		strings.Join(names, ", "), names[0],
	)
}

func askHub(ctx context.Context, deps env, tool string, args map[string]any) (string, error) {
	res, err := mcp.Ask(ctx, deps.client.Base, buildVersion(), tool, args)
	if err != nil {
		return "", fmt.Errorf("%w: %w", fetch.ErrNetwork, err)
	}

	var parts []string

	for _, content := range res.Content {
		if part, ok := content.(*sdk.TextContent); ok {
			parts = append(parts, part.Text)
		}
	}

	text := say.Clean(strings.Join(parts, "\n"))
	if res.IsError {
		return "", errors.New(text) //nolint:err113 // the hub's own words
	}

	return text, nil
}

func fenced(text string) string {
	found := docsFence.FindStringSubmatchIndex(text)
	if found == nil {
		return ""
	}

	rest := text[found[1]:]
	if end := strings.Index("\n"+rest, "\n"+text[found[2]:found[3]]); end >= 0 {
		rest = rest[:max(end-1, 0)]
	}

	return rest
}

func readDocs(text string) (string, []docsItem) {
	intro, listed, _ := strings.Cut(text, untrusted)
	body := fenced(listed)
	compact := strings.Contains(intro, namesOnly)
	items := []docsItem{}
	library, open, fresh := "", false, true

	for line := range strings.SplitSeq(body, "\n") {
		starts := fresh || compact
		fresh = line == ""

		if name, found := strings.CutPrefix(line, "library "); found && starts {
			library, open = name, false

			continue
		}

		if head := docsHead.FindStringSubmatch(line); head != nil && starts {
			items = append(items, newItem(library, head))
			open = true

			continue
		}

		if open && line != "" {
			items[len(items)-1].add(line)
		}
	}

	return intro, items
}

func newItem(library string, head []string) docsItem {
	module := ""
	if at := strings.LastIndex(head[2], "::"); at >= 0 {
		module = head[2][:at]
	}

	status := head[4]
	if status == "" {
		status = head[3]
	}

	return docsItem{
		Library: library, Module: module, Kind: head[1], Name: head[2], Status: status,
		Signature: "", Members: []string{}, Requires: []string{}, Ensures: []string{},
		Decreases: []string{}, Doc: "",
	}
}

func (i *docsItem) add(line string) {
	key, value, _ := strings.Cut(line, ": ")

	switch {
	case strings.HasPrefix(line, docIndent):
		i.Doc = strings.TrimPrefix(i.Doc+"\n"+strings.TrimPrefix(line, docIndent), "\n")
	case key == "members":
		i.Members = append(i.Members, value)
	case key == "requires":
		i.Requires = append(i.Requires, value)
	case key == "ensures":
		i.Ensures = append(i.Ensures, value)
	case key == "decreases":
		i.Decreases = append(i.Decreases, value)
	case i.Signature == "" && i.Doc == "":
		i.Signature = line
	case i.Doc == "":
		i.Doc = line
	default:
		i.Doc += "\n" + line
	}
}

func wrapped(out io.Writer, indent, text string) {
	line := indent

	for word := range strings.SplitSeq(text, " ") {
		switch {
		case strings.TrimSpace(line) == "":
			line += word
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > docsWidth:
			say.Printf(out, "%s\n", line)
			line = indent + "    " + word
		default:
			line += " " + word
		}
	}

	say.Printf(out, "%s\n", line)
}

func (i *docsItem) heading() string {
	if i.Signature != "" {
		return i.Signature
	}

	return i.Kind + " " + i.Name
}

func sharedRoot(items []docsItem) string {
	if len(items) == 0 {
		return ""
	}

	root, _, _ := strings.Cut(items[0].Name, "::")
	for at := range items {
		if !strings.HasPrefix(items[at].Name, root+"::") {
			return ""
		}
	}

	return root
}

func groupTitle(library, root string, item *docsItem) string {
	var parts []string

	if library != "" {
		parts = append(parts, "library "+library)
	}

	module := strings.TrimSuffix(strings.TrimPrefix(item.Module+"::", root+"::"), "::")

	switch {
	case module == "":
	case item.Kind == "method":
		parts = append(parts, "Methods of "+module)
	default:
		parts = append(parts, "Module "+module)
	}

	return strings.Join(parts, ", ")
}

func printList(out io.Writer, items []docsItem) {
	var order []string

	groups := map[string][]*docsItem{}
	libraries := slices.ContainsFunc(
		items,
		func(item docsItem) bool { return item.Library != items[0].Library },
	)

	shared := sharedRoot(items)

	for at := range items {
		item := &items[at]

		library := ""
		if libraries {
			library = item.Library
		}

		title := groupTitle(library, cmp.Or(item.Library, shared), item)
		if _, seen := groups[title]; !seen {
			order = append(order, title)
		}

		groups[title] = append(groups[title], item)
	}

	slices.SortStableFunc(
		order,
		func(left, right string) int { return min(len(left), 1) - min(len(right), 1) },
	)

	for _, title := range order {
		say.Printf(out, "\n")

		if title != "" {
			say.Printf(out, "%s\n", title)
		}

		for _, item := range groups[title] {
			switch {
			case item.Status == "":
				wrapped(out, "  ", item.heading())
			case item.Signature == "":
				wrapped(out, "  ", item.heading()+" ("+item.Status+")")
			default:
				wrapped(out, "  ", item.Signature)
				wrapped(out, "      ", item.Status)
			}
		}
	}
}

func printItems(out io.Writer, items []docsItem) {
	for at := range items {
		item := &items[at]

		say.Printf(out, "\n")

		if item.Library != "" {
			say.Printf(out, "library %s\n", item.Library)
		}

		status := ""
		if item.Status != "" {
			status = " (" + item.Status + ")"
		}

		wrapped(out, "", item.Kind+" "+item.Name+status)

		if item.Signature != "" {
			wrapped(out, "", item.Signature)
		}

		for _, part := range []struct {
			label string
			lines []string
		}{
			{"members", item.Members},
			{"requires", item.Requires},
			{"ensures", item.Ensures},
			{"decreases", item.Decreases},
		} {
			for _, line := range part.lines {
				wrapped(out, "    ", part.label+": "+line)
			}
		}

		if item.Doc != "" {
			for line := range strings.SplitSeq(item.Doc, "\n") {
				wrapped(out, "    ", line)
			}
		}
	}
}

func noSuchItem(res *fetch.Result, item string, items []docsItem) error {
	want := strings.ToLower(item)

	names := make([]string, 0, len(items))
	for at := range items {
		names = append(names, items[at].Name)
	}

	score := func(name string) int {
		low := strings.ToLower(name)
		last := low[strings.LastIndex(low, ":")+1:]

		if strings.Contains(low, want) {
			return 0
		}

		return min(distance(want, low), distance(want, last))
	}

	near := slices.DeleteFunc(names, func(name string) bool { return score(name) > maxDistance })
	slices.SortStableFunc(near, func(left, right string) int { return score(left) - score(right) })

	hint := "Run rtly docs " + res.Name + " to list what it has"
	if len(near) > 0 {
		hint = "Close names: " + strings.Join(near[:min(len(near), docsNames)], ", ")
	}

	return fmt.Errorf("%s %s has nothing named %s. %s", //nolint:err113 // names what was asked
		res.Name, res.Version, item, hint)
}

func printReadme(ctx context.Context, deps env, res *fetch.Result, asJSON bool) error {
	ask := map[string]any{keyName: res.Name, "version": res.Version}

	text, err := askHub(ctx, deps, toolReadme, ask)
	if err != nil {
		return err
	}

	readme := ""
	if _, after, found := strings.Cut(text, readmeHeader); found {
		readme = fenced(after)
	}

	switch {
	case asJSON:
		return printJSON(
			deps.stdout,
			readmeReply{Name: res.Name, Version: res.Version, Readme: readme},
		)
	case readme == "":
		say.Printf(deps.stdout, "%s %s has no README.\n", res.Name, res.Version)
	default:
		say.Printf(deps.stdout, "%s\n", strings.TrimRight(readme, "\n"))
	}

	return nil
}
