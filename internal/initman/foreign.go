package initman

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// The files of other tools that init takes over, in the order it looks for them.
const (
	MaracaFile = "maraca.toml"
	CargoFile  = "Rattle.json"
)

const (
	maxForeign = 256 << 10
	maxShown   = 100
	stdDep     = "std"
	keyName    = "name"
	keyVersion = "version"
	keyLicense = "license"
	keyAbout   = "description"
	keyPath    = "path"
)

var (
	ErrForeign = errors.New("nothing was taken over from the other tool")

	crateRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	moduleRE  = regexp.MustCompile(`^[a-z]([a-z0-9._-]{0,98}[a-z0-9])?$`)
	versionRE = regexp.MustCompile(`^\d{1,9}\.\d{1,9}\.\d{1,9}(-[0-9A-Za-z.-]{1,40})?$`)
	pathRE    = regexp.MustCompile(`^[A-Za-z0-9._+/-]{1,200}$`)
	shownRE   = regexp.MustCompile(`^[A-Za-z0-9._*^~<>=/:@+-]+$`)
	gitHubRE  = regexp.MustCompile(
		`^(?:https://)?github\.com/([A-Za-z0-9-]{1,39})/([A-Za-z0-9_][A-Za-z0-9._-]{0,99}?)(?:\.git)?/?$`,
	)
)

// foreignDep is a dependency as the other file states it.
type foreignDep struct{ name, want, path, repo string }

type foreignCrate struct {
	name, path string
	deps       []string
}

// foreign is what rtly reads from the file of another tool.
type foreign struct {
	tool, name, version, license, description string
	keywords                                  []string
	crates                                    []foreignCrate
	deps                                      []foreignDep
	lost                                      []string
}

// Shown quotes text from a stranger's file unless it is one plain word, so that it stays on one
// line, without control characters, and cannot pass for what rtly says.
func Shown(text string) string {
	if len(text) > maxShown {
		text = text[:maxShown] + "..."
	}

	if shownRE.MatchString(text) {
		return text
	}

	return strconv.QuoteToASCII(text)
}

// parseForeign reads the file of a tool. file is how a message names it.
func parseForeign(tool, file string, raw []byte) (*foreign, error) {
	if tool == CargoFile {
		return parseCargo(file, raw)
	}

	return parseMaraca(file, raw)
}

func table(value any) map[string]any {
	found, ok := value.(map[string]any)
	if !ok {
		return nil
	}

	return found
}

// take removes key and gives its text, leaving it in place when it is not text.
func take(from map[string]any, key string) string {
	text, ok := from[key].(string)
	if ok {
		delete(from, key)
	}

	return text
}

func takeList(from map[string]any, key string) []string {
	list, ok := from[key].([]any)
	if !ok {
		return nil
	}

	out := make([]string, 0, len(list))

	for _, one := range list {
		text, isText := one.(string)
		if !isText {
			return nil
		}

		out = append(out, text)
	}

	delete(from, key)

	return out
}

// leftOver names every key of from that nothing took.
func leftOver(prefix string, from map[string]any) []string {
	var out []string

	for _, key := range slices.Sorted(maps.Keys(from)) {
		full := prefix + key
		if below := table(from[key]); len(below) > 0 {
			out = append(out, leftOver(full+".", below)...)

			continue
		}

		out = append(out, full)
	}

	return out
}

func parseMaraca(file string, raw []byte) (*foreign, error) {
	var doc map[string]any

	_, err := toml.Decode(string(raw), &doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not valid TOML: %s", ErrForeign, file,
			Shown(err.Error()))
	}

	head := "package"
	if table(doc[head]) == nil {
		head = "seed"
	}

	own := table(doc[head])
	out := &foreign{
		tool: MaracaFile, name: take(own, keyName), version: take(own, keyVersion),
		license: take(own, keyLicense), description: take(own, keyAbout),
		keywords: takeList(own, "keywords"), crates: nil, deps: nil, lost: nil,
	}
	take(own, "kind")

	wanted := table(doc["dependencies"])
	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		out.deps = append(out.deps, maracaDep(name, wanted))
	}

	if len(own) == 0 {
		delete(doc, head)
	}

	if len(wanted) == 0 {
		delete(doc, "dependencies")
	}

	out.lost = leftOver("", doc)
	out.crates = []foreignCrate{{name: out.name, path: ".", deps: nil}}

	for _, dep := range out.deps {
		out.crates[0].deps = append(out.crates[0].deps, dep.name)
	}

	return out, nil
}

func maracaDep(name string, wanted map[string]any) foreignDep {
	dep := foreignDep{name: name, want: "", path: "", repo: ""}

	if text := take(wanted, name); text != "" {
		dep.want = text

		return dep
	}

	spec := table(wanted[name])
	dep.path, dep.want = take(spec, keyPath), take(spec, keyVersion)

	for _, key := range []string{"git", "repository"} {
		if text, ok := spec[key].(string); ok && gitHubRE.MatchString(text) {
			dep.repo = text

			delete(spec, key)
		}
	}

	if len(spec) == 0 {
		delete(wanted, name)
	}

	return dep
}

// RepoName is the package name that a GitHub address stands for, or empty.
func RepoName(address string) string {
	found := gitHubRE.FindStringSubmatch(address)
	if found == nil {
		return ""
	}

	return "github.com/" + strings.ToLower(found[1]+"/"+found[2])
}

func parseCargo(file string, raw []byte) (*foreign, error) {
	var doc map[string]any

	err := json.Unmarshal(raw, &doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a JSON object: %s", ErrForeign, file,
			Shown(err.Error()))
	}

	out := &foreign{
		tool: CargoFile, name: take(doc, keyName), version: take(doc, keyVersion),
		license: take(doc, keyLicense), description: take(doc, keyAbout),
		keywords: takeList(doc, "keywords"), crates: nil, deps: nil, lost: nil,
	}
	lost := map[string]bool{}

	crates := table(doc["crates"])
	for _, name := range slices.Sorted(maps.Keys(crates)) {
		spec := table(crates[name])
		out.crates = append(out.crates, foreignCrate{
			name: name, path: take(spec, keyPath), deps: takeList(spec, "deps"),
		})

		for _, key := range leftOver("crates.*.", spec) {
			lost[key] = true
		}
	}

	packages := table(doc["packages"])
	for _, name := range slices.Sorted(maps.Keys(packages)) {
		spec := table(packages[name])
		out.deps = append(out.deps, foreignDep{
			name: name, want: take(spec, keyVersion), path: take(spec, keyPath), repo: "",
		})

		for _, key := range leftOver("packages.*.", spec) {
			lost[key] = true
		}
	}

	delete(doc, "crates")
	delete(doc, "packages")
	out.lost = append(leftOver("", doc), slices.Sorted(maps.Keys(lost))...)

	return out, nil
}
