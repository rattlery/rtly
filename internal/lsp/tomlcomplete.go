package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const (
	kindProperty = 10
	kindModule   = 9
	kindValue    = 12
	askSearch    = "search"
	askVersions  = "versions"
)

const (
	// typingPause is how long no other word is typed before the hub is asked for one.
	typingPause = 300 * time.Millisecond
	// firstWait is the longest a completion waits for an answer that was never read.
	firstWait  = time.Second
	retryAfter = time.Minute
)

// tomlAnswer is what the hub last said for one completion.
type tomlAnswer struct {
	ready   chan struct{}
	when    time.Time
	items   []string
	running bool
	failed  bool
}

type tomlItem struct {
	Label    string       `json:"label"`
	Detail   string       `json:"detail,omitempty"`
	SortText string       `json:"sortText"`
	TextEdit tomlTextEdit `json:"textEdit"`
	Kind     int          `json:"kind"`
}

type tomlCompletions struct {
	Items      []tomlItem `json:"items"`
	Incomplete bool       `json:"isIncomplete"`
}

var (
	setting = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_]+)[ \t]*=`)
	keyHead = regexp.MustCompile(`^[ \t]*([A-Za-z_]*)$`)
	valHead = regexp.MustCompile(
		`^[ \t]*(min_tier|refuse_disputed|fail_on_weaker)[ \t]*=[ \t]*([A-Za-z_-]*)$`,
	)
)

func fileKeys() []string {
	return []string{
		keyDeps, keyMinTier, "refuse_disputed", "fail_on_weaker", "toolchain", "files_mirror",
		"witness_keys", "witness_quorum",
		"download_compiler",
	}
}

// cursor is where a completion was asked. quote is the start of the string it is in, or -1.
type cursor struct {
	line, quote int
	comment     bool
}

func cursorAt(text string, offset int) cursor {
	pos := cursor{line: strings.LastIndexByte(text[:offset], '\n') + 1, quote: -1, comment: false}

	for index := pos.line; index < offset && !pos.comment; index++ {
		index += pos.step(text[index], index)
	}

	return pos
}

// step reads one byte and gives the number of bytes after it that are part of it.
func (c *cursor) step(char byte, index int) int {
	switch {
	case c.quote >= 0 && char == '\\':
		return 1
	case char == '"' && c.quote >= 0:
		c.quote = -1
	case char == '"':
		c.quote = index
	case char == '#' && c.quote < 0:
		c.comment = true
	default:
	}

	return 0
}

func (t *tomlFeature) complete(ctx context.Context, doc *Document, params *tomlParams) any {
	list := tomlCompletions{Items: []tomlItem{}, Incomplete: false}

	if !t.opened(ctx, doc) {
		return list
	}

	offset := doc.Offset(params.Position, t.server.Encoding())
	pos := cursorAt(doc.Text, offset)

	add := func(from int, label, text, detail string, kind int) {
		list.Items = append(list.Items, tomlItem{
			TextEdit: tomlTextEdit{NewText: text, Range: t.span(doc, from, offset)},
			Label:    label,
			Detail:   detail,
			SortText: fmt.Sprintf("%05d", len(list.Items)),
			Kind:     kind,
		})
	}

	switch {
	case pos.comment:
	case pos.quote >= 0:
		dir := t.server.projectDir(filepath.Dir(doc.Path))
		t.completeString(ctx, dir, doc.Text, pos.quote+1, offset, &list, add)
	default:
		completeBare(doc.Text, pos.line, offset, add)
	}

	return list
}

type adder func(from int, label, text, detail string, kind int)

func completeBare(text string, line, offset int, add adder) {
	head := text[line:offset]

	if found := valHead.FindStringSubmatch(head); found != nil {
		values := []string{"true", "false"}
		if found[1] == keyMinTier {
			values = make([]string, 0, len(fetch.Tiers()))
			for _, name := range fetch.Tiers() {
				values = append(values, strconv.Quote(name))
			}
		}

		for _, value := range values {
			add(offset-len(found[2]), value, value, "", kindValue)
		}

		return
	}

	found := keyHead.FindStringSubmatch(head)
	if found == nil || strings.Count(text[:line], "[") > strings.Count(text[:line], "]") {
		return
	}

	set := map[string]bool{}
	for _, one := range setting.FindAllStringSubmatch(text, -1) {
		set[one[1]] = true
	}

	for _, key := range fileKeys() {
		if !set[key] {
			add(offset-len(found[1]), key, key+" = ", "", kindProperty)
		}
	}
}

// completeString offers names, and versions after the @, inside the dependencies.
func (t *tomlFeature) completeString(
	ctx context.Context, dir, text string, from, offset int, list *tomlCompletions, add adder,
) {
	keys := setting.FindAllStringSubmatch(text[:offset], -1)
	if len(keys) == 0 {
		return
	}

	switch keys[len(keys)-1][1] {
	case keyMinTier:
		for _, name := range fetch.Tiers() {
			add(from, name, name, "", kindValue)
		}

		return
	case keyDeps:
	default:
		return
	}

	typed := text[from:offset]
	name, rng, versions := strings.Cut(typed, "@")

	if versions {
		list.Incomplete = t.completeVersions(ctx, dir, name, rng, from+len(name)+1, add)

		return
	}

	// No words asks for any packages, so that an empty string offers a first list.
	words := searchWords(typed)
	found, _ := t.answer(ctx, askSearch, words, namesOf(dir, words))
	list.Incomplete = true

	for _, full := range found {
		add(from, full, full, "", kindModule)
	}
}

// completeVersions writes a caret range, or only the version after an operator already typed.
func (t *tomlFeature) completeVersions(
	ctx context.Context, dir, name, rng string, start int, add adder,
) bool {
	if !validName(lock.Moved(name)) {
		return false
	}

	found, waiting := t.answer(
		ctx,
		askVersions,
		lock.Moved(name),
		versionsOf(dir, lock.Moved(name)),
	)
	bare := strings.TrimLeft(rng, "^~<>= ")

	for _, version := range found {
		if bare == rng {
			add(start, version, "^"+version, "", kindValue)
		} else {
			add(start+len(rng)-len(bare), version, version, "", kindValue)
		}
	}

	return waiting
}

// searchWords is what to ask the search for a half-typed name: its last whole part.
func searchWords(typed string) string {
	parts := slices.DeleteFunc(
		strings.Split(strings.TrimPrefix(typed, lock.ShortHost), "/"),
		func(part string) bool { return part == "" },
	)
	if len(parts) == 0 {
		return ""
	}

	return parts[len(parts)-1]
}

type tomlFound struct {
	Packages []tomlFoundRow `json:"packages"`
}

type tomlFoundRow struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// hubAsk is one question of the hub, asked for the project in dir.
type hubAsk struct {
	read func(context.Context, *fetch.Client) ([]string, error)
	dir  string
}

func namesOf(dir, words string) hubAsk {
	read := func(ctx context.Context, client *fetch.Client) ([]string, error) {
		body, err := client.Search(ctx, words, 1)
		if err != nil {
			return nil, err //nolint:wrapcheck // only tested
		}

		var reply tomlFound

		err = json.Unmarshal(body, &reply)
		if err != nil {
			return nil, err //nolint:wrapcheck // only tested
		}

		names := make([]string, 0, len(reply.Packages))
		for _, row := range reply.Packages {
			if full := lock.Moved(row.Owner + "/" + row.Name); validName(full) {
				names = append(names, full)
			}
		}

		return names, nil
	}

	return hubAsk{read: read, dir: dir}
}

func versionsOf(dir, name string) hubAsk {
	read := func(ctx context.Context, client *fetch.Client) ([]string, error) {
		page, err := readPage(ctx, client, name)
		if err != nil {
			return nil, err
		}

		faults, err := client.Faults(ctx, name)
		if err != nil {
			return nil, err //nolint:wrapcheck // only tested
		}

		var (
			one tomlPackage
			out []string
		)

		one.Page, one.Faults = page, faults

		for _, listed := range page.Versions {
			if one.why(listed.Version) == "" {
				out = append(out, listed.Version)
			}
		}

		slices.SortFunc(out, func(a, b string) int {
			switch {
			case fetch.Older(a, b):
				return 1
			case fetch.Older(b, a):
				return -1
			default:
				return 0
			}
		})

		return out, nil
	}

	return hubAsk{read: read, dir: dir}
}

// answer gives what is in memory. Only a word never read before is waited for, and not for long:
// the hub is asked in the background once the typing pauses, and the flag says that an answer is
// still on its way.
func (t *tomlFeature) answer(
	ctx context.Context, kind, word string, ask hubAsk,
) ([]string, bool) {
	found := t.start(kind, word, ask) //nolint:contextcheck // it outlives the request
	if first := t.first(found); first != nil {
		select {
		case <-first:
		case <-ctx.Done():
		case <-time.After(firstWait):
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	return found.items, found.running || found.when.IsZero()
}

// start asks for an answer that is old, and gives what to wait on when there is none yet.
func (t *tomlFeature) start(kind, word string, ask hubAsk) *tomlAnswer {
	t.mu.Lock()
	defer t.mu.Unlock()

	key := kind + " " + word
	t.typed[kind] = key

	found := t.answers[key]
	if found == nil {
		found = new(tomlAnswer)
		t.answers[key] = found
	}

	keep := freshFor
	if found.failed {
		keep = retryAfter
	}

	if !found.running && time.Since(found.when) > keep {
		ready := make(chan struct{})
		found.running, found.ready = true, ready

		t.server.background(func(ctx context.Context) {
			defer close(ready)

			t.ask(ctx, kind, key, ask)
		})
	}

	return found
}

// first is what to wait on for an answer never read before, and nil for one that was.
func (t *tomlFeature) first(found *tomlAnswer) <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()

	if found.when.IsZero() {
		return found.ready
	}

	return nil
}

// ask asks the hub unless another word was typed during the pause.
func (t *tomlFeature) ask(ctx context.Context, kind, key string, ask hubAsk) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(typingPause):
	}

	t.mu.Lock()
	found := t.answers[key]
	passed := t.typed[kind] != key
	found.running = !passed
	// A word typed past before its answer is never asked, so nothing is kept of it.
	if passed && found.when.IsZero() {
		delete(t.answers, key)
	}
	t.mu.Unlock()

	if passed {
		return
	}

	var items []string

	client, err := t.connect(ask.dir)
	if err == nil {
		client.Warnings, client.Notes, client.Reuse = io.Discard, io.Discard, true
		items, err = ask.read(ctx, client)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	found.running, found.failed, found.when = false, err != nil, time.Now()

	if err == nil {
		found.items = items
	}
}

// onDisk reports whether the open text is what the file on disk holds.
func onDisk(path, text string) bool {
	if pkgdir.Strange(filepath.Dir(path), filepath.Base(path)) != "" {
		return false
	}

	data, err := os.ReadFile(path) //nolint:gosec // the project's own rtly.toml

	const mark = "\xef\xbb\xbf"

	return err == nil && strings.TrimPrefix(string(data), mark) == strings.TrimPrefix(text, mark)
}
