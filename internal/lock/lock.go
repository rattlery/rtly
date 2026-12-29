// Package lock reads and writes rtly.lock.
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/swap"
)

var (
	keyRE = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

	OwnerRE   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38})$`)
	NameRE    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	VersionRE = regexp.MustCompile(
		`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`,
	)
)

const ShortHost = "github.com/"

func Moved(name string) string {
	owner, _, err := manifest.ParseName(name)
	if err != nil || manifest.HasHost(owner) || !OwnerRE.MatchString(owner) {
		return name
	}

	return ShortHost + name
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func SplitName(name string) (string, string) {
	owner, pkg, _ := strings.CutLast(name, "/")

	return owner, pkg
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func Modules(name string) (string, string) {
	owner, pkg := SplitName(name)

	return manifest.ModuleName(manifest.Account(owner), pkg), manifest.ModuleName(owner, pkg)
}

func ShortName(name string) string {
	owner, pkg := SplitName(name)

	return manifest.Account(owner) + "/" + pkg
}

const (
	FileName = "rtly.lock"
	table    = "[[package]]"
	filePerm = 0o600
)

var (
	ErrFormat = errors.New("rtly.lock is malformed")
	ErrNewer  = errors.New("this lock file comes from a newer rtly, update with rtly self update")
	ErrRead   = errors.New("cannot read rtly.lock")
)

type Package struct {
	Name      string
	Version   string
	SHA256    string
	Publisher string
	//exhaustruct:optional
	Signed string
	//exhaustruct:optional
	Module string
	Index  int64
	Direct bool
}

func (p *Package) ModuleName() string {
	if p.Module != "" {
		return p.Module
	}

	short, full := Modules(p.Name)
	if p.Signed != "" {
		return short
	}

	return full
}

type File struct {
	Packages []Package
}

func Path(dir string) string { return filepath.Join(dir, FileName) }

func Read(dir string) (File, error) {
	data, err := swap.Read(Path(dir))
	if errors.Is(err, os.ErrNotExist) {
		return File{Packages: nil}, nil
	}

	if err != nil {
		return File{Packages: nil}, fmt.Errorf("%w: %s", ErrRead, plainCause(dir, err))
	}

	return Parse(data)
}

func plainCause(dir string, err error) string {
	info, statErr := os.Stat(Path(dir))
	if statErr == nil && info.IsDir() {
		return "it is a folder, not a file"
	}

	pathErr, ok := errors.AsType[*fs.PathError](err)
	if ok {
		err = pathErr.Err
	}

	return strings.ToLower(strings.TrimSuffix(err.Error(), "."))
}

// Parse leaves out the rows that are not a package name and version.
func Parse(data []byte) (File, error) {
	out, err := parseRows(data)
	if err != nil {
		return File{Packages: nil}, err
	}

	out.Packages = slices.DeleteFunc(out.Packages, func(p Package) bool { return !named(&p) })

	return out, nil
}

// Ignored names the rows of dir's rtly.lock that Read leaves out.
func Ignored(dir string) []string {
	data, err := os.ReadFile(Path(dir))
	if err != nil {
		return nil
	}

	file, err := parseRows(data)
	if err != nil {
		return nil
	}

	var out []string

	for _, pkg := range file.Packages {
		if !named(&pkg) {
			out = append(out, pkg.Name+"@"+pkg.Version)
		}
	}

	return out
}

func parseRows(data []byte) (File, error) {
	var out File

	rows, err := unconflicted(data)
	if err != nil {
		return File{Packages: nil}, err
	}

	for number, raw := range rows {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if line == table {
			out.Packages = append(
				out.Packages,
				Package{Name: "", Version: "", SHA256: "", Publisher: "", Index: 0, Direct: false},
			)

			continue
		}

		if len(out.Packages) == 0 {
			return File{Packages: nil}, fmt.Errorf(
				"%w: line %d is outside a package",
				ErrFormat,
				number+1,
			)
		}

		bad := assign(&out.Packages[len(out.Packages)-1], line)
		if bad != nil {
			return File{Packages: nil}, fmt.Errorf("line %d: %w", number+1, bad)
		}
	}

	for i := range out.Packages {
		move(&out.Packages[i])
	}

	err = validate(out)
	if err != nil {
		return File{Packages: nil}, err
	}

	return out, nil
}

func unconflicted(data []byte) ([]string, error) {
	data, err := swap.Text(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	rows := strings.Split(string(data), "\n")
	for number, row := range rows {
		if ConflictMarker(row) {
			return nil, fmt.Errorf("%w: line %d is a merge conflict marker", ErrFormat, number+1)
		}
	}

	return rows, nil
}

func Salvage(data []byte) File {
	var (
		out    File
		theirs bool
	)

	data, err := swap.Text(data)
	if err != nil {
		return out
	}

	for row := range strings.Lines(string(data)) {
		line := strings.TrimSpace(row)

		switch {
		case ConflictMarker(line):
			theirs = strings.HasPrefix(line, "=======")
		case theirs:
		case line == table:
			out.Packages = append(
				out.Packages,
				Package{Name: "", Version: "", SHA256: "", Publisher: "", Index: 0, Direct: false},
			)
		case len(out.Packages) > 0:
			if assign(&out.Packages[len(out.Packages)-1], line) != nil {
				continue
			}
		default:
		}
	}

	for i := range out.Packages {
		move(&out.Packages[i])
	}

	out.Packages = slices.DeleteFunc(out.Packages, func(p Package) bool { return !named(&p) })

	return out
}

// ConflictMarker tells that git left line in an unfinished merge.
func ConflictMarker(line string) bool {
	return strings.HasPrefix(line, "<<<<<<<") || strings.HasPrefix(line, "|||||||") ||
		strings.HasPrefix(line, "=======") || strings.HasPrefix(line, ">>>>>>>")
}

func move(pkg *Package) {
	full := Moved(pkg.Name)
	if full != pkg.Name {
		pkg.Signed, pkg.Name = pkg.Name, full
	}
}

// named reports whether the row may name a folder under .rtly/pkgs.
func named(pkg *Package) bool {
	owner, _, err := manifest.ParseName(pkg.Name)

	return err == nil && manifest.HasHost(owner) && VersionRE.MatchString(pkg.Version)
}

func validate(file File) error {
	for _, pkg := range file.Packages {
		if pkg.Name == "" || pkg.Version == "" || pkg.SHA256 == "" {
			return fmt.Errorf("%w: a package row is incomplete", ErrFormat)
		}

		short, full := Modules(pkg.Name)
		if pkg.Signed != "" && pkg.Signed != ShortName(pkg.Name) ||
			pkg.Module != "" && pkg.Module != short && pkg.Module != full {
			return fmt.Errorf("%w: the signed or module of %s is not its own", ErrFormat, pkg.Name)
		}
	}

	return nil
}

func newerKey(key string) error {
	switch key {
	case "name", "signed", "module", "version", "sha256", "publisher", "direct", "index":
		return nil
	}

	if !keyRE.MatchString(key) {
		return nil
	}

	return fmt.Errorf("%w: unknown key %q, %w", ErrFormat, key, ErrNewer)
}

func assign(pkg *Package, line string) error {
	key, val, found := strings.Cut(line, "=")
	if !found {
		return fmt.Errorf("%w: no key and value", ErrFormat)
	}

	key, val = strings.TrimSpace(key), strings.TrimSpace(val)

	err := newerKey(key)
	if err != nil {
		return err
	}

	if key == "direct" {
		if val != "true" && val != "false" {
			return fmt.Errorf("%w: direct is true or false", ErrFormat)
		}

		pkg.Direct = val == "true"

		return nil
	}

	if key == "index" {
		number, bad := strconv.ParseInt(val, 10, 64)
		if bad != nil || number < 0 {
			return fmt.Errorf("%w: bad index", ErrFormat)
		}

		pkg.Index = number

		return nil
	}

	text, err := strconv.Unquote(val)
	if err != nil {
		return fmt.Errorf("%w: value is not a quoted string", ErrFormat)
	}

	return setText(pkg, key, text)
}

func setText(pkg *Package, key, text string) error {
	switch key {
	case "name":
		pkg.Name = text
	case "signed":
		pkg.Signed = text
	case "module":
		pkg.Module = text
	case "version":
		pkg.Version = text
	case "sha256":
		pkg.SHA256 = text
	case "publisher":
		pkg.Publisher = text
	default:
		return fmt.Errorf("%w: no key name", ErrFormat)
	}

	return nil
}

func (f File) With(pkg *Package) File {
	rows := slices.Clone(f.Packages)
	next := *pkg

	for i := range rows {
		if rows[i].Name == next.Name {
			next.Direct = next.Direct || rows[i].Direct
			rows[i] = next

			return File{Packages: rows}
		}
	}

	return File{Packages: append(rows, next)}
}

func (f File) Find(name string) (Package, bool) {
	for _, pkg := range f.Packages {
		if pkg.Name == name {
			return pkg, true
		}
	}

	return Package{Name: "", Version: "", SHA256: "", Publisher: "", Index: 0, Direct: false}, false
}

// Holds reports whether the lock in dir names the package.
func Holds(dir, name string) bool {
	file, err := Read(dir)
	if err != nil {
		return false
	}

	_, found := file.Find(strings.ToLower(name))

	return found
}

func (f File) Encode() []byte {
	pkgs := slices.Clone(f.Packages)
	slices.SortFunc(
		pkgs,
		func(left, right Package) int { return strings.Compare(left.Name, right.Name) },
	)

	blocks := make([]string, 0, len(pkgs))

	for _, pkg := range pkgs {
		who := ""
		if pkg.Publisher != "" {
			who = "publisher = " + strconv.Quote(pkg.Publisher) + "\n"
		}

		mark := ""
		if pkg.Direct {
			mark = "direct = true\n"
		}

		signed := ""
		if pkg.Signed != "" && pkg.Signed != pkg.Name {
			signed = "signed = " + strconv.Quote(pkg.Signed) + "\n"
		}

		blocks = append(
			blocks,
			fmt.Sprintf(
				"%s\nname = %s\n%smodule = %s\nversion = %s\nsha256 = %s\n%sindex = %d\n%s",
				table,
				strconv.Quote(pkg.Name),
				signed,
				strconv.Quote(pkg.ModuleName()),
				strconv.Quote(pkg.Version),
				strconv.Quote(pkg.SHA256),
				who,
				pkg.Index,
				mark,
			),
		)
	}

	return []byte(strings.Join(blocks, "\n"))
}

const header = "# Written by rtly, the Rattle package manager. Packages come from Rattlery, https://rattlery.dev\n" +
	"# Commands: rtly help. To publish a library: rtly init, rtly init --ci, rtly publish --dry-run, " +
	"https://rattlery.dev/guides/publish.md\n"

func Write(dir string, file File) error {
	rows := file.Encode()

	old, err := swap.Read(Path(dir))

	full := append([]byte(header), rows...)
	same := bytes.ReplaceAll(old, []byte("\r\n"), []byte("\n"))

	if err == nil && (bytes.Equal(same, rows) || bytes.Equal(same, full)) {
		return nil
	}

	return Replace(dir, full)
}

// Replace swaps in a new rtly.lock and never writes through a link.
func Replace(dir string, data []byte) error {
	tmp, err := swap.Temp(dir, FileName+"-", swap.FilePerm)
	if err != nil {
		if path, found := errors.AsType[*os.PathError](err); found {
			return fmt.Errorf("cannot write %s in this folder: %w", FileName, path.Err)
		}

		return fmt.Errorf("write lock: %w", err)
	}

	_, err = tmp.Write(data)

	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = swap.Rename(tmp.Name(), Path(dir))
	}

	if err != nil {
		_ = os.Remove(tmp.Name()) //nolint:errcheck // the first failure is the one to report

		return fmt.Errorf("write lock: %w", err)
	}

	return nil
}
