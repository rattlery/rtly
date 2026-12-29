package calls

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
)

type crate struct {
	files fs.FS
	memo  *Memo
	seen  map[string]bool
	pkg   *Package
	root  *module
	name  string
	funcs []*function
	impls []implementation
	// file and dir say what open reads, and sources and loose what it found.
	file    string
	dir     string
	sources []*source
	loose   []loose
	opened  bool
	// test marks code that only tests use, made a crate that a build rule writes.
	test bool
	made bool
}

var (
	ruleStart  = regexp.MustCompile(`(?m)^(?:\s*rattle_(library|binary)|\w+)\(`)
	noteText   = regexp.MustCompile(`(?m)#.*$`)
	stringAttr = regexp.MustCompile(`(?m)\b(name|crate_name|root|crate_root)\s*=\s*"([^"]*)"`)
	oneSource  = regexp.MustCompile(`\bsrcs\s*=\s*\[\s*"([^":]*)",?\s*\]`)
	testOnly   = regexp.MustCompile(`\btestonly\s*=\s*(?:True|1)\b`)
)

type rule struct {
	dir     string
	name    string
	root    string
	library bool
	test    bool
	made    bool
}

func rules(files fs.FS) ([]rule, error) {
	var out []rule

	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && hidden(name):
			return fs.SkipDir
		case entry.IsDir() || !isBuild(files, name):
			return nil
		default:
		}

		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return err //nolint:wrapcheck // names the file
		}

		out = append(out, rulesIn(path.Dir(name), string(raw))...)

		return nil
	})

	return out, err //nolint:wrapcheck // names the file
}

func hidden(dir string) bool {
	name := path.Base(dir)

	return name != "." && strings.HasPrefix(name, ".") || name == "node_modules"
}

// isBuild also knows that Bazel ignores a BUILD beside a BUILD.bazel.
func isBuild(files fs.FS, name string) bool {
	if path.Base(name) != "BUILD" {
		return path.Base(name) == "BUILD.bazel"
	}

	_, err := fs.Stat(files, name+".bazel")

	return err != nil
}

func forTests(dir string) bool {
	return slices.ContainsFunc(strings.Split(dir, "/"), func(folder string) bool {
		return slices.Contains([]string{wordTest, "tests", "testdata"}, folder)
	})
}

func rulesIn(dir, text string) []rule {
	text = noteText.ReplaceAllString(text, "")
	starts := ruleStart.FindAllStringSubmatchIndex(text, -1)
	out := make([]rule, 0, len(starts))

	for _, loc := range starts {
		body := text[loc[1]:]
		if end := strings.Index(body, "\n)"); end >= 0 {
			body = body[:end]
		}

		made := rule{
			dir: dir, name: "", root: "", library: false, made: loc[2] < 0,
			test: forTests(dir) || testOnly.MatchString(body),
		}
		if !made.made {
			made.library = text[loc[2]:loc[3]] == "library"
		}

		made.fill(body)
		out = append(out, made)
	}

	return out
}

func (r *rule) fill(body string) {
	named := ""

	for _, found := range stringAttr.FindAllStringSubmatch(body, -1) {
		switch found[1] {
		case "name":
			r.name = found[2]
		case "crate_name":
			named = found[2]
		default:
			r.root = found[2]
		}
	}

	if named != "" {
		r.name = named
	}

	if only := oneSource.FindStringSubmatch(body); only != nil && r.root == "" {
		r.root = only[1]
	}
}

func (r *rule) file(files fs.FS) string {
	names := []string{"src/lib.rt", "src/lib.rs", "lib.rt", "lib.rs"}
	mains := []string{"src/main.rt", "src/main.rs", "main.rt", "main.rs"}

	switch {
	case r.root != "":
		names = []string{r.root}
	case r.library:
		names = append(names, mains...)
	default:
		names = append(mains, names...)
	}

	for _, name := range names {
		info, err := fs.Stat(files, path.Join(r.dir, name))
		if err == nil && info.Mode().IsRegular() {
			return path.Join(r.dir, name)
		}
	}

	return ""
}

func crates(files fs.FS, pkg *Package, memo *Memo) ([]*crate, error) {
	found, err := rules(files)
	if err != nil {
		return nil, err
	}

	var out []*crate

	loaded := map[string]bool{}

	for _, item := range withRoot(found, pkg) {
		file := ""
		if !item.made {
			file = item.file(files)
		}

		if loaded[file] || pkg != nil && (file == "" || item.test) {
			continue
		}

		loaded[file] = file != ""
		made := &crate{
			memo:    memo,
			files:   files,
			seen:    map[string]bool{},
			pkg:     pkg,
			root:    nil,
			name:    plain(item.name),
			funcs:   nil,
			impls:   nil,
			test:    item.test,
			made:    file == "",
			file:    file,
			dir:     path.Dir(file),
			sources: nil,
			loose:   nil,
			opened:  false,
		}
		made.root = newModule(made, nil, made.name)

		out = append(out, made)
	}

	return out, nil
}

// withRoot adds the crate that rtly builds without Bazel, for a top folder that has no rule.
func withRoot(found []rule, pkg *Package) []rule {
	if slices.ContainsFunc(found, func(item rule) bool {
		return item.dir == "." && !item.test && !item.made
	}) {
		return found
	}

	name := ""

	if pkg != nil {
		owner, short := lock.SplitName(pkg.Name)
		name = strings.ReplaceAll(manifest.Account(owner), "/", "__") + "__" + short
	}

	for _, library := range []bool{true, false} {
		found = append(found, rule{
			dir: ".", name: name, root: "", library: library, test: false, made: false,
		})
	}

	return found
}
