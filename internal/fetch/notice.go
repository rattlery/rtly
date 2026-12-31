package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/lock"
)

type Advisory struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Severity  string   `json:"severity"`
	Summary   string   `json:"summary"`
	URL       string   `json:"url"`
	Versions  []string `json:"versions"`
	Withdrawn bool     `json:"withdrawn"`
}

type deprecationNote struct {
	Message   string `json:"message"`
	Successor string `json:"successor"`
}

type claimsNote struct {
	CompilerHash string `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field
	Rattlec      string `json:"rattlec"`
}

type libraryNote struct {
	Proved int `json:"proved"`
}

type versionNote struct {
	Claims    claimsNote    `json:"claims"`
	Version   string        `json:"version"`
	Disputed  string        `json:"disputed"`
	Libraries []libraryNote `json:"libraries"`
	Recheck   recheckNote   `json:"recheck"`
	Fork      bool          `json:"fork"`
}

type recheckNote struct {
	CompilerHash string `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field
	Differs      int    `json:"differs"`
}

// ProvedWith holds the hashes of the compilers the hub knows to have proved a version.
type ProvedWith struct {
	Publisher string
	Rechecked string
	// Rattlec is the publisher's word for the tool, "rattle ..." for the Bazel compiler.
	Rattlec string
}

type packageNote struct {
	Deprecated *deprecationNote `json:"deprecated"`
	Latest     string           `json:"latest"`
	Versions   []versionNote    `json:"versions"`
}

func (n *packageNote) fork() []string {
	for idx := range n.Versions {
		if n.Versions[idx].Version == n.Latest && n.Versions[idx].Fork {
			return []string{"from a package whose newest version, " + n.Latest +
				", is written for the rattle-foundation compiler"}
		}
	}

	return nil
}

func (n *packageNote) deprecation() string {
	if n.Deprecated == nil {
		return ""
	}

	text := "deprecated: " + n.Deprecated.Message
	if !strings.ContainsAny(text[len(text)-1:], ".!?") {
		text += "."
	}

	if n.Deprecated.Successor != "" {
		text += " Use " + lock.Moved(n.Deprecated.Successor) + " instead."
	}

	return text
}

// Marks are what the hub holds against a version: results that differ, and a dispute.
type Marks struct {
	Disputed string
	Differs  int
}

// Lines words the marks as labels on the version.
func (m Marks) Lines() []string {
	var out []string

	if m.Differs > 0 {
		out = append(out, fmt.Sprintf(
			"failing its re-check: results that differ from its claims: %d", m.Differs))
	}

	if m.Disputed != "" {
		out = append(out, "disputed: "+m.Disputed)
	}

	return out
}

func (n *packageNote) marks(version string) Marks {
	var out Marks

	for idx := range n.Versions {
		if each := &n.Versions[idx]; each.Version == version {
			out = Marks{Disputed: each.Disputed, Differs: each.Recheck.Differs}
		}
	}

	return out
}

func (n *packageNote) doubts(version string) []string { return n.marks(version).Lines() }

func (v *versionNote) provesNothing() bool {
	proves := func(library libraryNote) bool { return library.Proved > 0 }

	return v.Libraries != nil && !slices.ContainsFunc(v.Libraries, proves)
}

func (n *packageNote) provedWith(version string) ProvedWith {
	for idx := range n.Versions {
		if each := &n.Versions[idx]; each.Version == version && !each.provesNothing() {
			return ProvedWith{
				Publisher: each.Claims.CompilerHash,
				Rechecked: each.Recheck.CompilerHash,
				Rattlec:   each.Claims.Rattlec,
			}
		}
	}

	return ProvedWith{Publisher: "", Rechecked: "", Rattlec: ""}
}

func (n *packageNote) disputed(version string) string {
	for idx := range n.Versions {
		if n.Versions[idx].Version == version {
			return n.Versions[idx].Disputed
		}
	}

	return ""
}

func (a *Advisory) hits(name, version string) bool {
	return !a.Withdrawn && lock.Moved(a.Name) == lock.Moved(name) &&
		(slices.Contains(a.Versions, "*") || slices.Contains(a.Versions, version))
}

func (a *Advisory) line() string {
	text := fmt.Sprintf("advisory %s (%s): %s", a.ID, a.Severity, a.Summary)
	if a.URL != "" {
		text += " " + a.URL
	}

	return text
}

func (c *Client) Advisories(ctx context.Context) ([]Advisory, error) {
	body, err := c.getStatic(ctx, "/v0/advisories")
	if err != nil {
		return nil, err
	}

	var feed struct {
		Advisories []Advisory `json:"advisories"`
	}

	err = json.Unmarshal(body, &feed)
	if err != nil {
		return nil, fmt.Errorf("%w: advisory feed: %w", ErrVerify, err)
	}

	seen := map[[2]string]bool{}

	return slices.DeleteFunc(feed.Advisories, func(a Advisory) bool {
		key := [2]string{a.ID, lock.Moved(a.Name)}
		repeat := seen[key]
		seen[key] = true

		return repeat
	}), nil
}

// noticeFeed is Advisories for a warning, where a feed the hub refuses was not read either.
func (c *Client) noticeFeed(ctx context.Context) ([]Advisory, error) {
	feed, err := c.Advisories(ctx)
	if errors.Is(err, ErrRefused) {
		err = fmt.Errorf("%w: the advisory feed: %s", ErrNetwork, err.Error())
	}

	return feed, err
}

func (c *Client) packageNote(ctx context.Context, spec Spec) (packageNote, error) {
	var note packageNote

	body, err := c.getPage(ctx, "/v0/packages/"+spec.Owner+"/"+spec.Name)
	if errors.Is(err, ErrRefused) {
		return note, nil
	}

	if err != nil {
		return note, err
	}

	err = json.Unmarshal(body, &note)
	if err != nil {
		return note, fmt.Errorf("%w: package %s: %w", ErrVerify, spec.Full(), err)
	}

	return note, nil
}

func (c *Client) Doubts(ctx context.Context, name, version string) ([]string, error) {
	marks, err := c.Marked(ctx, name, version)

	return marks.Lines(), err
}

// Marked is what Doubts words.
func (c *Client) Marked(ctx context.Context, name, version string) (Marks, error) {
	owner, pkg := lock.SplitName(name)

	note, err := c.packageNote(ctx, Spec{Owner: owner, Name: pkg, Version: version})

	return note.marks(version), err
}

// RefuseDisputed fails a disputed version where the project's rtly.toml asks for that.
// A hub that cannot say is left to the warnings about disputes.
func (c *Client) RefuseDisputed(ctx context.Context, dir, name, version string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return Fail(ErrUsage, err.Error())
	}

	if !cfg.RefuseDisputed {
		return nil
	}

	owner, pkg := lock.SplitName(name)
	spec := Spec{Owner: owner, Name: pkg, Version: version}

	note, err := c.packageNote(ctx, spec)
	if err != nil {
		if c.Offline {
			c.NotCheckedf(
				"disputes",
				"whether %s@%s is disputed, which refuse_disputed asks for",
				name,
				version,
			)
		}

		return nil
	}

	reason := note.disputed(version)
	if reason == "" {
		return nil
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s@%s is disputed: %s. rtly.toml has refuse_disputed = true: set it to false to accept it.",
		spec.Full(),
		version,
		strings.TrimSuffix(reason, "."),
	))
}

func (c *Client) yankNote(ctx context.Context, spec Spec) (string, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return "", err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return "", err
	}

	for idx := range rows {
		if rows[idx].Vers != spec.Version || !rows[idx].Yanked {
			continue
		}

		if rows[idx].YankReason == "" {
			return "yanked", nil
		}

		return "yanked: " + rows[idx].YankReason, nil
	}

	return "", nil
}

type Standing struct {
	Said   string
	Unread bool
}

// Withdrawn says what Audit says of a yank and a deprecation, empty when there is neither.
func (c *Client) Withdrawn(ctx context.Context, spec Spec) Standing {
	yanked, yankErr := c.yankNote(ctx, spec)
	note, noteErr := c.packageNote(ctx, spec)

	said := []string{yanked, note.deprecation()}

	said = slices.DeleteFunc(said, func(part string) bool { return part == "" })

	return Standing{Said: strings.Join(said, "; "), Unread: yankErr != nil || noteErr != nil}
}

// FixFor names the newest version, within rng if set, that is free of the yank or advisory
// on the current one. affected is false when the current one has neither.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) FixFor(ctx context.Context, name, current, rng string) (string, bool, error) {
	feed, rows, err := c.feedAndRows(ctx, name)
	if err != nil {
		return "", false, err
	}

	advised := func(version string) bool {
		return slices.ContainsFunc(feed, func(a Advisory) bool { return a.hits(name, version) })
	}

	affected := advised(current) || slices.ContainsFunc(rows, func(row indexRow) bool {
		return row.Vers == current && row.Yanked
	})
	if !affected {
		return "", false, nil
	}

	return newestFree(rows, advised, current, rng), true, nil
}

func newestFree(rows []indexRow, advised func(string) bool, current, rng string) string {
	fix := ""

	for i := range rows {
		row := &rows[i]

		usable := !row.Yanked && !advised(row.Vers) && newer(row.Vers, current) &&
			(rng == "" || constraint.Match(rng, row.Vers))
		if usable && (fix == "" || newer(row.Vers, fix)) {
			fix = row.Vers
		}
	}

	return fix
}

func (c *Client) feedAndRows(ctx context.Context, name string) ([]Advisory, []indexRow, error) {
	owner, pkg := lock.SplitName(name)

	feed, err := c.Advisories(ctx)
	if err != nil {
		return nil, nil, err
	}

	body, err := c.getStatic(ctx, "/index/"+owner+"/"+pkg)
	if err != nil {
		return nil, nil, err
	}

	rows, err := parseIndex(body, Spec{Owner: owner, Name: pkg, Version: ""})

	return feed, rows, err
}

// Fault says why a version should not be taken. Why is empty for one with nothing against it.
type Fault struct {
	Why string `json:"why,omitempty"`
	// Gone is a yank or an advisory, which a project on the version moves off.
	Gone   bool `json:"gone,omitempty"`
	Yanked bool `json:"yanked,omitempty"`
}

// Faults has every version of the index. With an error beside them, a fault may be missing.
func (c *Client) Faults(ctx context.Context, name string) (map[string]Fault, error) {
	owner, pkg := lock.SplitName(name)
	spec := Spec{Owner: owner, Name: pkg, Version: ""}

	feed, feedErr := c.noticeFeed(ctx)

	rows, err := c.indexRows(ctx, spec)
	if err != nil {
		return nil, err
	}

	note, noteErr := c.packageNote(ctx, spec)
	out := make(map[string]Fault, len(rows))

	for idx := range rows {
		row := &rows[idx]
		why := note.doubts(row.Vers)
		fault := Fault{Why: "", Gone: row.Yanked, Yanked: row.Yanked}

		if row.Yanked {
			why = append(why, "yanked")
		}

		for i := range feed {
			if feed[i].hits(spec.Full(), row.Vers) {
				fault.Gone = true

				why = append(why, feed[i].line())
			}
		}

		fault.Why = strings.Join(why, "; ")
		out[row.Vers] = fault
	}

	return out, errors.Join(feedErr, noteErr)
}

func (c *Client) problems(
	ctx context.Context, spec Spec, feed []Advisory,
) (Finding, packageNote, error) {
	found := Finding{
		Name: spec.Full(), Version: spec.Version, Problems: nil, Warnings: nil, Deprecated: false,
	}

	yanked, err := c.yankNote(ctx, spec)
	if err != nil {
		return found, packageNote{Deprecated: nil, Latest: "", Versions: nil}, err
	}

	note, noteErr := c.packageNote(ctx, spec)
	found.Deprecated = note.Deprecated != nil

	var out []string

	for _, line := range []string{yanked, note.deprecation()} {
		if line != "" {
			out = append(out, line)
		}
	}

	for i := range feed {
		if feed[i].hits(spec.Full(), spec.Version) {
			out = append(out, feed[i].line())
		}
	}

	found.Problems, found.Warnings = out, append(note.doubts(spec.Version), note.fork()...)

	if noteErr != nil {
		return found, note, fmt.Errorf(
			"could not check %s@%s: %w", spec.Full(), spec.Version, noteErr,
		)
	}

	return found, note, nil
}

func (c *Client) Notices(
	ctx context.Context, name, version string,
) ([]string, ProvedWith, error) {
	owner, pkg := lock.SplitName(name)
	spec := Spec{Owner: owner, Name: pkg, Version: version}

	feed, feedErr := c.noticeFeed(ctx)

	found, note, err := c.problems(ctx, spec, feed)
	lines := slices.Concat(found.Problems, found.Warnings)

	return lines, note.provedWith(spec.Version), errors.Join(feedErr, err)
}

type Finding struct {
	Name       string
	Version    string
	Problems   []string
	Warnings   []string
	Deprecated bool
}

func (c *Client) Audit(ctx context.Context, file lock.File) ([]Finding, error) {
	feed, err := c.Advisories(ctx)
	if err != nil {
		return nil, err
	}

	c.WarmNotes(ctx, file.Packages)

	var out []Finding

	for _, pkg := range file.Packages {
		owner, name := lock.SplitName(pkg.Name)

		found, _, err := c.problems(ctx, Spec{Owner: owner, Name: name, Version: pkg.Version}, feed)
		if err != nil {
			return nil, err
		}

		if len(found.Problems)+len(found.Warnings) > 0 {
			found.Name = pkg.Name
			out = append(out, found)
		}
	}

	return out, nil
}
