// Package lock reads and writes rtly.lock.
package lock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	FileName = "rtly.lock"
	table    = "[[package]]"
	filePerm = 0o600
)

var (
	ErrFormat = errors.New("rtly.lock is malformed")
	ErrRead   = errors.New("cannot read rtly.lock")
)

type Package struct {
	Name      string
	Version   string
	SHA256    string
	Publisher string
	Index     int64
	Direct    bool
}

type File struct {
	Packages []Package
}

func Path(dir string) string { return filepath.Join(dir, FileName) }

func Read(dir string) (File, error) {
	data, err := os.ReadFile(Path(dir))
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

func Parse(data []byte) (File, error) {
	var out File

	for number, raw := range strings.Split(string(data), "\n") {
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
			return File{
				Packages: nil,
			}, fmt.Errorf(
				"%w: line %d is outside a package",
				ErrFormat,
				number+1,
			)
		}

		err := assign(&out.Packages[len(out.Packages)-1], line)
		if err != nil {
			return File{Packages: nil}, fmt.Errorf("line %d: %w", number+1, err)
		}
	}

	err := validate(out)
	if err != nil {
		return File{Packages: nil}, err
	}

	return out, nil
}

func validate(file File) error {
	for _, pkg := range file.Packages {
		if pkg.Name == "" || pkg.Version == "" || pkg.SHA256 == "" {
			return fmt.Errorf("%w: a package row is incomplete", ErrFormat)
		}
	}

	return nil
}

func assign(pkg *Package, line string) error {
	key, val, found := strings.Cut(line, "=")
	if !found {
		return fmt.Errorf("%w: no key and value", ErrFormat)
	}

	key, val = strings.TrimSpace(key), strings.TrimSpace(val)

	if key == "direct" {
		if val != "true" && val != "false" {
			return fmt.Errorf("%w: direct is true or false", ErrFormat)
		}

		pkg.Direct = val == "true"

		return nil
	}

	if key == "index" {
		number, err := strconv.ParseInt(val, 10, 64)
		if err != nil || number < 0 {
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
	case "version":
		pkg.Version = text
	case "sha256":
		pkg.SHA256 = text
	case "publisher":
		pkg.Publisher = text
	default:
		return fmt.Errorf("%w: unknown key %q", ErrFormat, key)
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

		blocks = append(
			blocks,
			fmt.Sprintf(
				"%s\nname = %s\nversion = %s\nsha256 = %s\n%sindex = %d\n%s",
				table,
				strconv.Quote(pkg.Name),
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

func Write(dir string, file File) error {
	tmp := Path(dir) + ".tmp"

	err := os.WriteFile(tmp, file.Encode(), filePerm)
	if err != nil {
		return fmt.Errorf("write lock: %w", err)
	}

	err = os.Rename(tmp, Path(dir))
	if err != nil {
		return fmt.Errorf("replace lock: %w", err)
	}

	return nil
}
