package bazel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/starlark"
)

var continued = regexp.MustCompile("\\\\\r?\n")

const (
	rattleModule = "rattle"
	rattlePath   = ".rtly/rattle"
	userImport   = "try-import %workspace%/user.bazelrc"
)

type rcQueued struct {
	path           string
	home, optional bool
}

// rcKnown is what the lines of the rc files are held against.
type rcKnown struct {
	locked  map[string]string
	modules []string
}

// Changes are what the project's files do to the code that Bazel builds.
type Changes struct{ Replaced, Unknown []string }

// Unknown reads MODULE.bazel and the rc files. replaced says where they take one of modules from
// elsewhere than locked, and unknown names the places that are not known to leave the code as it is.
// locked has the version of every locked module, and modules are those that are judged.
func Unknown(dir string, locked map[string]string, modules []string) Changes {
	replaced := moduleOverrides(dir, locked, modules)
	unknown := append(swaps(dir), unknownModule(dir, locked)...)
	known := rcKnown{locked: locked, modules: modules}
	queue := startFiles(dir)
	seen := map[string]bool{}

	for ; len(queue) > 0; queue = queue[1:] {
		one := queue[0]
		if seen[one.path] {
			continue
		}

		seen[one.path] = true

		text, why := rcOwn(dir, one)
		if why != "" {
			unknown = append(unknown, why)
		}

		replaced = append(replaced, rcOverrides(string(text), modules)...)
		odd, next := known.read(dir, one, string(text))
		unknown = append(unknown, odd...)
		queue = append(queue, next...)
	}

	slices.Sort(replaced)

	return Changes{Replaced: slices.Compact(replaced), Unknown: unknown}
}

// read names the lines of one rc file that are not known, and the files that it imports.
func (k *rcKnown) read(dir string, one rcQueued, text string) ([]string, []rcQueued) {
	name := filepath.Base(one.path)
	if one.home {
		name = "your own " + name
	}

	var (
		odd  []string
		next []rcQueued
	)

	for number, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")

		if path := rtlyImport(line); path != "" && !one.home {
			next = append(next, rcQueued{
				path: filepath.Join(dir, filepath.FromSlash(path)), home: false, optional: true,
			})

			continue
		}

		if !k.line(line, one.home) {
			odd = append(odd, fmt.Sprintf("line %d of %s", number+1, name))
		}

		if match := importLine.FindStringSubmatch(line); match != nil {
			next = append(next, importedBy(dir, one, match))
		}
	}

	return odd, next
}

// importedBy is the file of an import line, which stays the user's own only outside the project.
func importedBy(dir string, from rcQueued, match []string) rcQueued {
	out := rcQueued{path: imported(dir, match), home: false, optional: match[1] != ""}
	if from.home {
		_, inside := below(dir, out.path)
		out.home = !inside
	}

	return out
}

// rcOverrides are the flags of an rc file that take one of modules from elsewhere.
func rcOverrides(text string, modules []string) []string {
	var out []string

	for line := range strings.SplitSeq(continued.ReplaceAllString(text, ""), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}

		if !strings.ContainsAny(line, `"'`) {
			line, _, _ = strings.Cut(line, " #")
		}

		words := strings.Fields(strings.NewReplacer(`"`, "", "'", "", `\`, "").Replace(line))
		for idx, word := range words {
			flag, value, joined := strings.Cut(word, "=")
			if !joined && idx+1 < len(words) {
				value = words[idx+1]
			}

			name, _, _ := strings.Cut(value, "=")
			if module := overriddenBy(flag, name, modules); module != "" {
				out = append(out, "an rc file has "+flag+" of "+module)
			}
		}
	}

	return out
}

// overridden is which of modules the override flag of this name takes, or nothing.
func overriddenBy(flag, name string, modules []string) string {
	var covers func(string) bool

	switch flag {
	case "--override_module":
		covers = func(module string) bool { return name == module }
	case "--override_repository", "--inject_repository":
		covers = func(module string) bool { return strings.Contains(name, module) }
	default:
		return ""
	}

	if at := slices.IndexFunc(modules, covers); at >= 0 {
		return modules[at]
	}

	return ""
}

// moduleOverrides are the overrides of modules in MODULE.bazel and the files that it includes.
func moduleOverrides(dir string, locked map[string]string, modules []string) []string {
	_, err := os.Lstat(filepath.Join(dir, moduleFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	root := overridesIn(moduleText(dir))

	var out []string

	for _, got := range overridesIn(WholeModule(dir)) {
		if !slices.Contains(modules, got.module) || got.plain && got.version == locked[got.module] {
			continue
		}

		where := "a file that MODULE.bazel includes"
		same := func(one override) bool { return one.kind == got.kind && one.module == got.module }

		if slices.ContainsFunc(root, same) {
			where = moduleFile
		}

		out = append(out, where+" has a "+got.kind+" of "+got.module+
			": Bazel may build something else than rtly checks.")
	}

	return out
}

// startFiles are the rc files that Bazel or a person may take up unasked.
func startFiles(dir string) []rcQueued {
	queue := []rcQueued{{path: filepath.Join(dir, rcFile), home: false, optional: true}}

	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".bazelrc") && entry.Name() != rcFile {
				path := filepath.Join(dir, entry.Name())
				queue = append(queue, rcQueued{path: path, home: false, optional: true})
			}
		}
	}

	home, err := os.UserHomeDir()
	if err == nil {
		queue = append(
			queue,
			rcQueued{path: filepath.Join(home, rcFile), home: true, optional: true},
		)
	}

	return queue
}

// rcOwn is the text of one rc file, or why it cannot be told what it holds.
//
//nolint:gocritic // the text and the reason
func rcOwn(dir string, one rcQueued) ([]byte, string) {
	if !one.home {
		why := refused(dir, one.path)
		if why != "" {
			return nil, why
		}
	}

	info, err := os.Stat(one.path)
	if one.optional && errors.Is(err, os.ErrNotExist) {
		return nil, ""
	}

	unreadable := "the rc file " + filepath.Base(one.path) + " cannot be read"
	if err != nil || !info.Mode().IsRegular() || info.Size() > rcMost {
		return nil, unreadable
	}

	text, err := os.ReadFile(one.path)
	if err != nil {
		return nil, unreadable
	}

	return text, ""
}

// refused says why a file of the project is not opened, or nothing.
func refused(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "an rc file is outside the project, which is not read"
	}

	if pkgdir.LinkedOnWay(dir, rel) {
		return filepath.ToSlash(rel) + " is a link, which is not followed"
	}

	return ""
}

// rtlyImport is the file that one of the import lines of rtly names, or nothing.
func rtlyImport(line string) string {
	if !slices.Contains([]string{cacheImport, stdImport, localImport, userImport}, line) {
		return ""
	}

	_, file, _ := strings.Cut(line, "%workspace%/")

	return file
}

// line tells whether one line of an rc file is a comment, a line rtly writes or plain options.
func (k *rcKnown) line(line string, home bool) bool {
	odd := func(char rune) bool { return char != '\t' && (char < ' ' || char > '~') }
	text := strings.TrimSpace(line)

	switch {
	case strings.HasSuffix(line, `\`):
		// Bazel joins it with the next line, also inside a word.
		return false
	case text == "" || strings.HasPrefix(text, "#"):
		return true
	case strings.ContainsFunc(text, odd):
		return false
	}

	text = strings.TrimSuffix(text, rcMark)

	return k.written(text) || plainOptions(text, home)
}

// written tells whether rtly writes this line itself.
func (k *rcKnown) written(line string) bool {
	if slices.Contains(RegistryLines(), line) || line+"\n" == cacheLines {
		return true
	}

	command, flag, _ := strings.Cut(line, " ")

	version, std := strings.CutPrefix(flag, "--disk_cache="+stdShown)
	if std && (command == "build" || command == "test") {
		return config.ValidVersion(version)
	}

	if command != "common" {
		return false
	}

	if rest, ours := strings.CutPrefix(line, localFlag); ours {
		module, folder, _ := strings.Cut(rest, "=")

		return k.locked[module] != "" && !slices.Contains(k.modules, module) &&
			folder == "%workspace%/"+localDir+"/"+module
	}

	return toolchainFlag(flag)
}

// rcUnquoted is the word that rtly quoted as flag, or the word itself when it needs no quotes.
func rcUnquoted(flag string) (string, bool) {
	inner, quoted := strings.CutPrefix(flag, `"`)
	if !quoted {
		return flag, !strings.ContainsAny(flag, " \t#\"'\\")
	}

	inner, quoted = strings.CutSuffix(inner, `"`)
	rest := strings.NewReplacer(`\\`, "", `\"`, "").Replace(inner)

	return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(inner),
		quoted && !strings.Contains(rest, `"`)
}

// toolchainFlag tells whether flag gives Rattle from a folder that rtly toolchain made.
func toolchainFlag(flag string) bool {
	word, ok := rcUnquoted(flag)
	if !ok {
		return false
	}

	folder, rattle := strings.CutPrefix(word, rattleFlag)
	home, err := os.UserHomeDir()

	if !rattle || err != nil || !filepath.IsAbs(folder) {
		return false
	}

	_, inside := below(filepath.Join(home, ".rattle", "workspaces"), folder)

	return inside
}

//nolint:revive // the user's own rc file may say more
func plainOptions(line string, home bool) bool {
	words := strings.Fields(line)

	comment := func(word string) bool { return strings.HasPrefix(word, "#") }
	if at := slices.IndexFunc(words, comment); at >= 0 {
		words = words[:at]
	}

	if len(words) < len([]string{"command", "flag"}) || strings.ContainsAny(line, `"'\`) {
		return false
	}

	command, _, _ := strings.Cut(words[0], ":")
	if !rcCommand(command, home) {
		return false
	}

	return !slices.ContainsFunc(words[1:], func(word string) bool {
		flag, _, _ := strings.Cut(word, "=")

		return !plainFlag(flag) && (!home || !homeFlag(flag))
	})
}

// plainFlag tells of an option that cannot change what code is built.
func plainFlag(flag string) bool {
	switch flag {
	case "--announce_rc", "--color", "--curses", "--jobs", "--keep_going", "--noshow_progress",
		"--show_progress", "--show_timestamps", "--test_output", "--test_summary",
		"--verbose_failures":
		return true
	default:
		return false
	}
}

// homeFlag tells of an option by which the user's own rc file says where Bazel keeps its files.
func homeFlag(flag string) bool {
	switch flag {
	case "--disk_cache", "--output_user_root", "--remote_cache", "--repository_cache":
		return true
	default:
		return false
	}
}

func rcCommand(command string, home bool) bool {
	switch command {
	case "always", "aquery", "build", "common", "coverage", "cquery", "fetch", "info", "mod",
		"query", "run", "test":
		return true
	default:
		return home && command == "startup"
	}
}

// unknownModule names the places of MODULE.bazel that are not known to leave the code as locked.
func unknownModule(dir string, locked map[string]string) []string {
	path := filepath.Join(dir, moduleFile)

	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return []string{moduleFile + ", which cannot be read"}
	}

	place := func(line int) string { return fmt.Sprintf("line %d of %s", line, moduleFile) }

	calls, line, err := starlark.Calls(string(raw))
	if err != nil && line == 0 {
		return []string{moduleFile + ", which is not plain calls"}
	}

	if err != nil {
		return []string{place(line)}
	}

	var out []string

	for _, call := range calls {
		if !knownCall(&call, locked) {
			out = append(out, place(call.Line))
		}
	}

	return out
}

func knownCall(call *starlark.Call, locked map[string]string) bool {
	switch call.Name {
	case "module":
		return knownModule(call, locked)
	case "bazel_dep":
		return knownDep(call, locked)
	case singleOverride:
		return keysOf(call, "module_name", "version") && pinned(call, "module_name", locked)
	case "local_path_override":
		return keysOf(call, "module_name", "path") &&
			call.Args["module_name"].Text == rattleModule && call.Args["path"].Text == rattlePath
	default:
		return false
	}
}

func knownModule(call *starlark.Call, locked map[string]string) bool {
	return keysOf(call, "name", "version", "repo_name", "compatibility_level") &&
		freeName(call.Args["name"].Text, locked) && freeName(call.Args["repo_name"].Text, locked)
}

// knownDep holds a locked module to its locked version, and no other to the name of one.
func knownDep(call *starlark.Call, locked map[string]string) bool {
	name, repo := call.Args["name"].Text, call.Args["repo_name"].Text

	return keysOf(call, "name", "version", "repo_name", "dev_dependency") && name != "" &&
		(locked[name] == "" || pinned(call, "name", locked)) &&
		(repo == "" || repo == name || freeName(repo, locked))
}

// pinned tells whether the call names a locked module at its locked version.
func pinned(call *starlark.Call, key string, locked map[string]string) bool {
	version := locked[call.Args[key].Text]

	return version != "" && version == call.Args["version"].Text
}

// freeName tells whether a repository of this name cannot stand in for a locked module.
func freeName(repo string, locked map[string]string) bool {
	return locked[repo] == "" && repo != rattleModule
}

// keysOf tells whether the call has no other argument than keys, each of the kind it takes.
func keysOf(call *starlark.Call, keys ...string) bool {
	for key, value := range call.Args {
		number := key == "dev_dependency" || key == "compatibility_level"
		if !slices.Contains(keys, key) || value.String == number {
			return false
		}
	}

	return true
}
