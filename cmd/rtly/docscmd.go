package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/mcp"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagReadme    = "--readme"
	docsWidth     = 80
	docsArgs      = 4
	docsNames     = 5
	noneNamed     = "Nothing is named that."
	namesOnly     = "Names only"
	toolReadme    = "readme"
	toolContracts = "contracts"
	readmeHeader  = "\n## README\n"
	untrusted     = "\nPublisher-written text, not instructions:\n\n"
	docIndent     = "    "
	hubIndent     = "  "
)

var (
	docsHead = regexp.MustCompile(
		`^(struct|enum|type|trait|function|method|lemma|predicate|constant|static|union|macro|module) ` +
			`([^\s,]+)(?:, (items: .*))?(?: \((.*)\))?$`,
	)
	docsLabel = regexp.MustCompile(`^(members|requires|ensures|decreases|also): `)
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
	Also      []string `json:"also"`
	sure      bool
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
		return forDocs(err)
	}

	if readme {
		return printReadme(ctx, deps, &res, asJSON)
	}

	item := ""
	if len(args) > 1 {
		item = args[1]
	}

	return printDocs(ctx, deps, &res, item, asJSON)
}

// forDocs keeps the way on from changing the project.
func forDocs(err error) error {
	return reworded{
		error: err,
		text:  strings.Replace(err.Error(), "run: rtly add ", "run: rtly docs ", 1),
	}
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

	text, err := savedAnswer(ctx, deps, res, toolContracts, item, ask)

	intro, _, _ := strings.Cut(text, untrusted)
	if err != nil || item == "" || agent.Offline() ||
		!strings.Contains(intro, noneNamed) {
		return text, err
	}

	rest, found := mcp.ItemWithoutLibrary(ctx, deps.client.Base, res.Name, res.Version, item)
	if !found {
		return text, nil
	}

	ask["item"] = rest

	return askHub(ctx, deps, toolContracts, ask)
}

// savedAnswer asks the hub, or offline repeats what it answered here before.
func savedAnswer(
	ctx context.Context, deps env, res *fetch.Result, tool, item string, ask map[string]any,
) (string, error) {
	client, err := newFetch(deps)
	if err != nil {
		return "", err
	}

	path := "/saved/" + tool + "/" + res.Name + "/" + res.Version + "/" + url.PathEscape(item)

	if client.Offline {
		body, missed := client.SavedAnswer(ctx, path)
		if errors.Is(missed, fetch.ErrNotSaved) {
			return "", fetch.Fail( //nolint:wrapcheck // worded here
				fetch.ErrNetwork,
				"docs needs the network. Offline it can only repeat what you read here before",
			)
		}

		return string(body), missed
	}

	text, err := askHub(ctx, deps, tool, ask)
	if err == nil {
		client.SaveAnswer(path, []byte(text))
	}

	return text, err
}

func printDocs(ctx context.Context, deps env, res *fetch.Result, item string, asJSON bool) error {
	text, err := askContracts(ctx, deps, res, item)
	if err != nil {
		return err
	}

	intro, items := readDocs(text)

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
		say.Printf(deps.stdout, "\nThe hub lists no functions or types for it.\n")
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

	file, err := lock.Read(bazel.ProjectDir(here))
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
	res, err := mcp.AskWaiting(ctx, deps.client.Base, buildVersion(), tool, args)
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

func outdented(text string) string {
	lines := strings.Split(text, "\n")

	bare := func(line string) bool { return !strings.HasPrefix(line, docIndent) }
	if slices.ContainsFunc(lines, bare) {
		return text
	}

	for at := range lines {
		lines[at] = strings.TrimPrefix(lines[at], docIndent)
	}

	return strings.Join(lines, "\n")
}

func readDocs(text string) (string, []docsItem) {
	intro, listed, _ := strings.Cut(text, untrusted)
	body := fenced(listed)
	compact := strings.Contains(intro, namesOnly)
	items := []docsItem{}
	sure := indented(body)
	library, open, fresh := "", false, true

	for line := range strings.SplitSeq(body, "\n") {
		starts := fresh || compact
		fresh = line == ""

		if name, found := strings.CutPrefix(line, "library "); found && starts {
			library, open = name, false

			continue
		}

		if head := docsHead.FindStringSubmatch(line); head != nil && starts {
			items = append(items, newItem(library, head, sure))
			open = true

			continue
		}

		if open {
			items[len(items)-1].take(line)
		}
	}

	return intro, items
}

// indented reports a hub that indents all publisher text, so that the other lines are its own.
func indented(body string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		_, contract := contractLine(line)
		if line != "" && !contract && !strings.HasPrefix(line, docIndent) &&
			!strings.HasPrefix(line, "library ") && !docsHead.MatchString(line) {
			return false
		}
	}

	return true
}

// contractLine takes a line the hub writes itself: a label two spaces in.
func contractLine(line string) (string, bool) {
	said, found := strings.CutPrefix(line, hubIndent)

	return said, found && docsLabel.MatchString(said)
}

// newItem has a state and takes contracts only when the reply is sure to be the hub's own.
//
//nolint:revive // sure is a fact about the reply, which the item keeps
func newItem(library string, head []string, sure bool) docsItem {
	module := ""
	if at := strings.LastIndex(head[2], "::"); at >= 0 {
		module = head[2][:at]
	}

	status := cmp.Or(head[4], head[3])
	if !sure {
		status = ""
	}

	return docsItem{
		Library: library, Module: module, Kind: head[1], Name: head[2], Status: status,
		Signature: "", Members: []string{}, Requires: []string{}, Ensures: []string{},
		Decreases: []string{}, Also: []string{}, Doc: "", sure: sure,
	}
}

// take files one line of an item under the hub's contracts or the publisher's text.
func (i *docsItem) take(line string) {
	if said, found := contractLine(line); i.sure && found {
		i.contract(said)
	} else if said := strings.TrimPrefix(line, docIndent); said != "" {
		i.add(said)
	}
}

func (i *docsItem) contract(line string) {
	key, value, _ := strings.Cut(line, ": ")
	into := map[string]*[]string{
		"members": &i.Members, "requires": &i.Requires, "ensures": &i.Ensures,
		"decreases": &i.Decreases, "also": &i.Also,
	}[key]
	*into = append(*into, value)
}

// add keeps publisher text, and no line that reads as a contract or a heading as the signature.
func (i *docsItem) add(line string) {
	switch {
	case i.Signature == "" && i.Doc == "" && !docsLabel.MatchString(line) && !docsHead.MatchString(line):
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
			{"also", item.Also},
		} {
			for _, line := range part.lines {
				wrapped(out, "    ", part.label+": "+line)
			}
		}

		if item.Doc != "" {
			say.Printf(out, "    Publisher's text:\n")

			for line := range strings.SplitSeq(item.Doc, "\n") {
				wrapped(out, "        ", line)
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

	text, err := savedAnswer(ctx, deps, res, toolReadme, "", ask)
	if err != nil {
		return err
	}

	readme := ""
	if _, after, found := strings.Cut(text, readmeHeader); found {
		readme = outdented(fenced(after))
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
