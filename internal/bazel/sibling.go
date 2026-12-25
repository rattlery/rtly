package bazel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/starlark"
)

// The lines rtly override writes into MODULE.bazel for a package that rtly.lock does not hold.
const (
	siblingStart = "# rtly override "
	siblingEnd   = "# rtly override end"
)

var (
	anyModule = regexp.MustCompile(`\bmodule_name\s*=\s*["']([^"']*)["']`)

	errBlock      = errors.New("is not as rtly wrote it, so nothing was changed")
	errOverridden = errors.New("only one override per module is allowed, so nothing was changed")
)

// cutSibling gives text without the lines of pkg, those lines, and whether there were any.
// It fails on a block that holds more, or less, than rtly wrote.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func cutSibling(text, pkg string) (string, string, bool, error) { //nolint:revive // as above
	from, body, offset, first := -1, 0, 0, 0
	number := 0

	for line := range strings.SplitAfterSeq(text, "\n") {
		next := offset + len(line)
		trimmed := strings.TrimSpace(line)
		number++

		switch {
		case from < 0 && trimmed == siblingStart+pkg:
			from, body, first = offset, next, number
		case from >= 0 && strings.HasPrefix(trimmed, siblingStart):
			at := notOurs(text[body:offset])
			if trimmed == siblingEnd && at < 0 {
				return text[:from] + text[next:], text[from:next], true, nil
			}

			return text, "", false, brokenBlock(pkg, first+max(at+1, 0))
		default:
		}

		offset = next
	}

	if from >= 0 {
		return text, "", false, brokenBlock(pkg, first+max(notOurs(text[body:])+1, 0))
	}

	return text, "", false, nil
}

func brokenBlock(pkg string, line int) error {
	return fmt.Errorf("look at line %d of %s: the override block of %s %w. "+
		"Put its end line \"%s\" back, or take the block out by hand",
		line, moduleFile, pkg, errBlock, siblingEnd)
}

// notOurs says on which line of the inside of a block something stands that rtly did not write, or -1.
func notOurs(inside string) int {
	call := localCall.FindString(inside)
	module := ""

	for name := range starlark.LocalFolders(call) {
		module = name
	}

	rest := strings.Replace(inside, call, strings.Repeat("\n", strings.Count(call, "\n")), 1)

	for _, dep := range depCall.FindAllStringSubmatch(rest, -1) {
		if nameOf(dep[1]) == module {
			rest = strings.Replace(
				rest,
				dep[0],
				strings.Repeat("\n", strings.Count(dep[0], "\n")),
				1,
			)

			break
		}
	}

	left := strings.TrimLeft(rest, " \t\r\n")
	if left == "" && module != "" {
		return -1
	}

	return strings.Count(rest[:len(rest)-len(left)], "\n")
}

// AddSibling makes MODULE.bazel take pkg from folder, under the module name folder states.
// It gives no name, and writes nothing, where folder states none or the project has an
// override of its own for it.
func AddSibling(dir, pkg, folder string) (string, error) {
	before := moduleText(dir)
	module := ModuleStated(moduleText(folder))

	rest, own, had, err := cutSibling(before, pkg)
	if err != nil {
		return "", err
	}

	if !IsProject(dir) || !takes(rest, module) {
		return "", nil
	}

	err = theirOverride(rest, module)
	if err != nil {
		return "", err
	}

	end := "\n"
	if strings.Contains(before, "\r\n") {
		end = "\r\n"
	}

	block := strings.Join(siblingLines(dir, pkg, folder, rest), end) + end

	_, err = changeModule(dir, func(text string) string {
		if had {
			return strings.Replace(text, own, block, 1)
		}

		if text != "" && !strings.HasSuffix(text, "\n") {
			text += end
		}

		return text + block
	})

	return module, err
}

// theirOverride fails when rest already overrides module, in whatever way.
func theirOverride(rest, module string) error {
	for _, theirs := range overrideLine.FindAllStringSubmatch(starlark.Uncommented(rest), -1) {
		if name := anyModule.FindStringSubmatch(theirs[2]); len(name) > 1 && name[1] == module {
			return fmt.Errorf("%s already has a %s of %s, and %w",
				moduleFile, theirs[1], module, errOverridden)
		}
	}

	return nil
}

// takes tells whether the project whose other lines are rest can be given module from a folder.
func takes(rest, module string) bool {
	return moduleNameRE.MatchString(module) && module != "rattle" &&
		module != ModuleStated(rest)
}

func siblingLines(dir, pkg, folder, rest string) []string {
	stated := moduleText(folder)
	module := ModuleStated(stated)
	lines := []string{siblingStart + pkg}
	declared := slices.ContainsFunc(
		depCall.FindAllStringSubmatch(starlark.Uncommented(rest), -1),
		func(call []string) bool { return nameOf(call[1]) == module },
	)

	if !declared {
		dep := fmt.Sprintf("bazel_dep(name = %q", module)
		if version := moduleArg(stated, "version"); version != "" {
			dep += fmt.Sprintf(", version = %q", version)
		}

		lines = append(lines, dep+")")
	}

	path, err := filepath.Rel(dir, folder)
	if err != nil {
		path = folder
	}

	return append(lines, fmt.Sprintf("local_path_override(module_name = %q, path = %q)",
		module, filepath.ToSlash(path)), siblingEnd)
}

// Siblings lists the packages that AddSibling made MODULE.bazel take from a folder.
func Siblings(dir string) []Local {
	text := moduleText(dir)

	var out []Local

	for line := range strings.SplitSeq(text, "\n") {
		pkg, found := strings.CutPrefix(strings.TrimSpace(line), siblingStart)
		if !found || pkg == "end" {
			continue
		}

		_, own, whole, err := cutSibling(text, pkg)
		if err != nil || !whole {
			continue
		}

		for module, path := range starlark.LocalFolders(own) {
			folder := filepath.FromSlash(path)
			if !filepath.IsAbs(folder) {
				folder = filepath.Join(dir, folder)
			}

			full, err := filepath.Abs(folder)
			if err == nil {
				folder = full
			}

			_, err = os.Stat(folder)
			out = append(out, Local{
				Name: pkg, Folder: folder, Missing: err != nil, module: module, Stale: false,
			})
		}
	}

	return out
}

// RemoveSibling takes the lines of pkg out of MODULE.bazel. It gives the module they named
// when the project no longer declares it, and says whether there were any.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func RemoveSibling(dir, pkg string) (string, bool, error) {
	_, own, had, err := cutSibling(moduleText(dir), pkg)
	if !had {
		return "", false, err
	}

	_, err = changeModule(dir, func(text string) string {
		rest, _, _, bad := cutSibling(text, pkg)
		if bad != nil {
			return text
		}

		return rest
	})

	module := ""
	for name := range starlark.LocalFolders(own) {
		module = name
	}

	return module, true, err
}
