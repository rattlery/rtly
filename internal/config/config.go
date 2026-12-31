// Package config reads rtly.toml, the project's settings for rtly.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	FileName        = "rtly.toml"
	keyRetired      = "cooldown_hours"
	keyWitnessKeys  = "witness_keys"
	keyQuorum       = "witness_quorum"
	keyMinTier      = "min_tier"
	keyRefuse       = "refuse_disputed"
	keyToolchain    = "toolchain"
	keyMirror       = "files_mirror"
	keyDownload     = "download_compiler"
	keyDependencies = "dependencies"
	keyLicences     = "allowed_licenses"
	KeyFailOnWeaker = "fail_on_weaker"
	filePerm        = swap.FilePerm
)

var (
	ErrFormat = errors.New("rtly.toml is malformed")

	listed         = regexp.MustCompile(`("(?:[^"\\]|\\.)*")[ \t]*,?[ \t]*`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

type Config struct {
	Ranges map[string]string
	// FilesMirror is nil when the file does not set it, and empty for no mirror.
	FilesMirror  *string
	MinTier      string
	Toolchain    string
	WitnessKeys  []string
	Dependencies []string
	// AllowedLicenses is what rtly audit accepts, and empty for no check.
	AllowedLicenses []string
	WitnessQuorum   int
	RefuseDisputed  bool
	FailOnWeaker    bool
	// DownloadCompiler allows rtly to download Rattlery's toolchain for this project.
	DownloadCompiler bool
	DownloadNamed    bool
}

func Load(dir string) (Config, error) {
	cfg := Config{
		WitnessKeys:     nil,
		Dependencies:    nil,
		AllowedLicenses: nil,
		Ranges:          map[string]string{},
		FilesMirror:     nil,
		WitnessQuorum:   0,
		MinTier:         "",
		Toolchain:       "",
		RefuseDisputed:  false, FailOnWeaker: false,
		DownloadCompiler: false, DownloadNamed: false,
	}

	path := filepath.Join(dir, FileName)

	data, err := swap.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}

	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", FileName, err)
	}

	data, err = swap.Text(data)
	if err != nil {
		return cfg, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	lines := strings.Split(string(data), "\n")
	if at := slices.IndexFunc(lines, lock.ConflictMarker); at >= 0 {
		return cfg, fmt.Errorf("%w: line %d is a merge conflict marker", ErrFormat, at+1)
	}

	top := topLines(lines)

	_, err = readTables(lines, top)
	if err != nil {
		return cfg, err
	}

	lines = lines[:top]

	for number := 0; number < len(lines); number++ {
		if code(lines[number]) == "" {
			continue
		}

		end := listEnd(lines, number)

		err = cfg.set(number+1, joined(lines[number:end+1]))
		if err != nil {
			return cfg, err
		}

		number = end
	}

	return cfg, nil
}

func code(line string) string {
	out, _, _ := strings.Cut(line, "#")

	return strings.TrimSpace(out)
}

func joined(lines []string) string {
	parts := make([]string, len(lines))
	for index, line := range lines {
		parts[index] = code(line)
	}

	return strings.Join(parts, " ")
}

func openList(line string) bool {
	_, val, found := strings.Cut(line, "=")

	return found && strings.HasPrefix(strings.TrimSpace(val), "[") && !strings.HasSuffix(line, "]")
}

func (c *Config) set(number int, line string) error {
	key, val, found := strings.Cut(line, "=")
	key, val = strings.TrimSpace(key), strings.TrimSpace(val)

	switch {
	case !found:
		return fmt.Errorf(
			"%w: line %d: expected key = value, such as %s = [\"github.com/acme/widgets\"]",
			ErrFormat,
			number,
			keyDependencies,
		)
	case key == keyWitnessKeys:
		return setList(number, key, val, &c.WitnessKeys)
	case key == keyDependencies:
		return c.setRanges(number, key, val)
	case key == keyMinTier:
		return c.setTier(number, val)
	case key == keyRefuse:
		return c.setRefuse(number, val)
	case key == keyToolchain:
		return c.setToolchain(number, val)
	case key == keyQuorum:
		return c.setQuorum(number, val)
	case key == keyMirror:
		return c.setMirror(number, val)
	}

	return c.setOther(number, key, val)
}

func (c *Config) setOther(number int, key, val string) error {
	switch key {
	case keyLicences:
		return c.setLicences(number, val)
	case KeyFailOnWeaker:
		return setFlag(number, key, val, &c.FailOnWeaker)
	case keyDownload:
		c.DownloadNamed = true

		return setFlag(number, key, val, &c.DownloadCompiler)
	case keyRetired:
		return nil
	}

	return fmt.Errorf(
		"%w: line %d: unknown key %q, only %s, %s, %s, %s, %s, %s, %s, %s, %s and %s are known",
		ErrFormat, number, key, keyWitnessKeys, keyQuorum, keyMinTier, keyRefuse, keyToolchain,
		keyMirror, keyLicences, KeyFailOnWeaker, keyDownload, keyDependencies,
	)
}

func (c *Config) setLicences(number int, val string) error {
	err := setList(number, keyLicences, val, &c.AllowedLicenses)
	if err != nil {
		return err
	}

	for _, entry := range c.AllowedLicenses {
		id, exception, with := strings.Cut(entry, " WITH ")
		if !knownLicence(strings.TrimSuffix(id, "+")) ||
			with && len(strings.Fields(exception)) != 1 {
			return fmt.Errorf(
				"%w: line %d: %s holds SPDX ids such as \"MIT\" or \"Apache-2.0\", not %q",
				ErrFormat, number, keyLicences, entry,
			)
		}
	}

	return nil
}

func knownLicence(licence string) bool {
	hash := manifest.Hash(nil)
	_, code := manifest.CacheKey(manifest.Manifest{
		Name: "acme/probe", Version: "0.0.0", Description: "probe", License: licence,
		Toolchain: hash, CacheKey: "", Keywords: nil, Deps: nil,
		Files: []manifest.File{{Role: "source", Hash: hash, Size: 1}},
	})

	return code == "" && !strings.Contains(licence, " ")
}

// A dependency entry is "github.com/owner/name", or "github.com/owner/name@range".
func (c *Config) setRanges(number int, key, val string) error {
	var entries []string

	err := setList(number, key, val, &entries)
	if err != nil {
		return err
	}

	c.Dependencies = []string{}
	seen := map[string]bool{}

	for _, entry := range entries {
		name, rng, ranged := strings.Cut(entry, "@")
		name = lock.Moved(name)

		if ranged {
			err = constraint.Check(rng)
			if err != nil {
				return fmt.Errorf("%w: line %d: %w", ErrFormat, number, err)
			}

			c.Ranges[name] = rng
		}

		if !seen[name] {
			seen[name] = true
			c.Dependencies = append(c.Dependencies, name)
		}
	}

	return nil
}

func (c *Config) setQuorum(number int, val string) error {
	count, err := strconv.Atoi(val)
	if err != nil || count < 0 {
		return fmt.Errorf(
			"%w: line %d: %s is a whole number, 0 or more",
			ErrFormat,
			number,
			keyQuorum,
		)
	}

	c.WitnessQuorum = count

	return nil
}

func (c *Config) setTier(number int, val string) error {
	text, err := strconv.Unquote(val)
	if err != nil {
		return fmt.Errorf("%w: line %d: %s is a quoted tier name", ErrFormat, number, keyMinTier)
	}

	c.MinTier = text

	return nil
}

func (c *Config) setRefuse(number int, val string) error {
	return setFlag(number, keyRefuse, val, &c.RefuseDisputed)
}

func setFlag(number int, key, val string, dst *bool) error {
	if val != "true" && val != "false" {
		return fmt.Errorf("%w: line %d: %s is true or false", ErrFormat, number, key)
	}

	*dst = val == "true"

	return nil
}

func (c *Config) setMirror(number int, val string) error {
	text, err := strconv.Unquote(val)
	if err != nil || text != "" && !strings.HasPrefix(text, "https://") {
		return fmt.Errorf(
			"%w: line %d: %s is a quoted https address, or \"\" for none",
			ErrFormat,
			number,
			keyMirror,
		)
	}

	c.FilesMirror = &text

	return nil
}

func (c *Config) setToolchain(number int, val string) error {
	text, err := strconv.Unquote(val)
	if err != nil || !ValidVersion(text) {
		return fmt.Errorf(
			"%w: line %d: %s is a quoted release version",
			ErrFormat,
			number,
			keyToolchain,
		)
	}

	c.Toolchain = text

	return nil
}

func ValidVersion(version string) bool {
	return versionPattern.MatchString(version)
}

func SetDownloadCompiler(dir string, allowed bool) error {
	return setLine(dir, keyDownload, strconv.FormatBool(allowed), nil)
}

func SetToolchain(dir, version string) error {
	if !ValidVersion(version) {
		return fmt.Errorf("%w: %q is not a release version", ErrFormat, version)
	}

	return setLine(dir, keyToolchain, strconv.Quote(version), nil)
}

func AddDependency(dir string, names ...string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	all := slices.Concat(cfg.Dependencies, names)
	slices.Sort(all)
	all = slices.Compact(all)

	if len(all) == len(cfg.Dependencies) {
		return nil
	}

	return setDependencies(dir, all, cfg.Ranges)
}

func RemoveDependency(dir, name string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	if !slices.Contains(cfg.Dependencies, name) {
		return nil
	}

	return setDependencies(dir, slices.DeleteFunc(cfg.Dependencies, func(item string) bool {
		return item == name
	}), cfg.Ranges)
}

// Rewrite writes the dependencies line again, with the names as Load reads them.
func Rewrite(dir string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	return setDependencies(dir, cfg.Dependencies, cfg.Ranges)
}

// SetRange limits a listed dependency to a range, or lifts the limit when rng is empty.
func SetRange(dir, name, rng string, also ...string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	unlisted := slices.DeleteFunc(append(also, name), func(item string) bool {
		return slices.Contains(cfg.Dependencies, item)
	})
	if cfg.Ranges[name] == rng && len(unlisted) == 0 {
		return nil
	}

	if rng == "" {
		delete(cfg.Ranges, name)
	} else {
		cfg.Ranges[name] = rng
	}

	all := slices.Concat(cfg.Dependencies, unlisted)
	slices.Sort(all)

	return setDependencies(dir, slices.Compact(all), cfg.Ranges)
}

func setDependencies(dir string, names []string, ranges map[string]string) error {
	slices.Sort(names)

	quoted := make([]string, len(names))
	for i, item := range names {
		if rng := ranges[item]; rng != "" {
			item += "@" + rng
		}

		quoted[i] = strconv.Quote(item)
	}

	return setLine(dir, keyDependencies, "["+strings.Join(quoted, ", ")+"]", quoted)
}

func setLine(dir, key, value string, items []string) error {
	path := filepath.Join(dir, FileName)

	data, err := swap.Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", FileName, err)
	}

	data, err = swap.Text(data)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFormat, err)
	}

	line := key + " = " + value
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	top := topLines(lines)
	lines, tables := lines[:top:top], lines[top:]
	lines, found := replaceKey(lines, key, line, items)

	if !found {
		lines = append(lines, line)
	}

	if len(data) == 0 {
		lines = lines[1:]
	}

	lines = append(lines, tables...)

	err = swap.File(path, []byte(strings.Join(lines, "\n")+"\n"), filePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", FileName, err)
	}

	return nil
}

// replaceKey rewrites every setting of key, and says whether there was one.
func replaceKey(lines []string, key, line string, items []string) ([]string, bool) {
	found := false

	for index := 0; index < len(lines); index++ {
		name, _, ok := strings.Cut(lines[index], "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}

		found = true

		if end := listEnd(lines, index); end > index {
			block := relist(lines[index:end+1], items)
			lines = slices.Replace(lines, index, end+1, block...)
			index += len(block) - 1

			continue
		}

		before, _, _ := strings.Cut(lines[index], "#")
		lines[index] = line + lines[index][len(strings.TrimRight(before, " \t\r")):]
	}

	return lines, found
}

func listEnd(lines []string, start int) int {
	if !openList(code(lines[start])) {
		return start
	}

	last := len(lines) - 1
	for end := start + 1; end < last; end++ {
		if strings.HasSuffix(code(lines[end]), "]") {
			return end
		}
	}

	return last
}

type relisted struct {
	left   map[string]string
	indent string
	end    string
	out    []string
	last   int
}

// relist writes items into a list over several lines, keeping its order, indents and comments.
func relist(block, items []string) []string {
	list := relisted{left: map[string]string{}, indent: "  ", end: "", out: nil, last: -1}
	for _, item := range items {
		list.left[entryName(item)] = item
	}

	closing := len(block) - 1
	for index, raw := range block[:closing] {
		at := commentStart(raw)

		text, comment := raw[:at], raw[at:]
		if index > 0 && listed.MatchString(text) {
			list.indent = leading(text)
		}

		list.keep(text, comment)
	}

	list.close(block[closing])
	list.add(items)

	return append(list.out, list.end)
}

// keep adds a line, unless all it held was entries that are gone.
func (l *relisted) keep(text, comment string) {
	had := listed.MatchString(text)
	text = listed.ReplaceAllStringFunc(text, l.swap)

	if had && comment == "" && strings.TrimSpace(text) == "" {
		return
	}

	if listed.MatchString(text) {
		l.last = len(l.out)
	}

	l.out = append(l.out, text+comment)
}

func (l *relisted) swap(match string) string {
	old := listed.FindStringSubmatch(match)[1]
	name := entryName(old)

	item, keep := l.left[name]
	if !keep {
		return ""
	}

	delete(l.left, name)

	return strings.Replace(match, old, item, 1)
}

func (l *relisted) close(raw string) {
	at := commentStart(raw)

	text, comment := raw[:at], raw[at:]
	if listed.MatchString(text) {
		l.indent = leading(text)
	}

	before, after, _ := strings.Cut(listed.ReplaceAllStringFunc(text, l.swap), "]")
	l.end = "]" + after + comment

	if listed.MatchString(before) {
		l.last = len(l.out)
	}

	if strings.TrimSpace(before) != "" {
		l.out = append(l.out, before)
	}
}

// add puts the new entries last, with a comma after the one before them.
func (l *relisted) add(items []string) {
	var added []string

	for _, item := range items {
		if _, keep := l.left[entryName(item)]; keep {
			added = append(added, l.indent+item+",")
		}
	}

	if len(added) > 0 && l.last >= 0 {
		l.out[l.last] = withComma(l.out[l.last])
	}

	l.out = append(l.out, added...)
}

func withComma(line string) string {
	at := commentStart(line)

	text, comment := line[:at], line[at:]
	trimmed := strings.TrimRight(text, " \t\r")

	if strings.HasSuffix(trimmed, ",") || strings.HasSuffix(trimmed, "[") {
		return line
	}

	return trimmed + "," + text[len(trimmed):] + comment
}

// commentStart is where the comment begins, or the length of a line without one.
func commentStart(line string) int {
	if at := strings.IndexByte(line, '#'); at >= 0 {
		return at
	}

	return len(line)
}

func leading(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func entryName(quoted string) string {
	text, err := strconv.Unquote(quoted)
	if err != nil {
		return quoted
	}

	name, _, _ := strings.Cut(text, "@")

	return lock.Moved(name)
}

func setList(number int, key, val string, dst *[]string) error {
	inner, ok := strings.CutPrefix(val, "[")
	inner, closed := strings.CutSuffix(inner, "]")

	if !ok || !closed {
		return fmt.Errorf("%w: line %d: %s is a list in [ ]", ErrFormat, number, key)
	}

	for item := range strings.SplitSeq(inner, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}

		text, err := strconv.Unquote(item)
		if err != nil {
			return fmt.Errorf("%w: line %d: %s holds quoted values", ErrFormat, number, key)
		}

		*dst = append(*dst, text)
	}

	return nil
}
