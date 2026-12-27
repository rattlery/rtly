package toolchain

import (
	"encoding/binary"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Bazel never stores or asks for the empty blob.
const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// No entry or tree of the standard library comes near this.
const stdMessage = 16 << 20

// Field numbers of ActionResult, Tree and what they hold, from Bazel's remote execution API.
const (
	resultFile     = 2
	resultFolder   = 3
	outputPath     = 1
	fileDigest     = 2
	fileExecutable = 4
	folderTree     = 3
	folderSorted   = 4
	digestHash     = 1
	digestSize     = 2
	treeRoot       = 1
	treeChild      = 2
	resultStdout   = 6
	resultStderr   = 8
	directoryFile  = 1
	directoryDir   = 2
	nodeName       = 1
	nodeDigest     = 2
)

const (
	wireNumber = 0
	wireBytes  = 2
	wireBits   = 3
	wireMask   = 7
)

var (
	stdOutput = regexp.MustCompile(`^bazel-out/[^/]+/bin/external/rattle\+/`)
	stdHex    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// rule says how often a field may come and as what: bytes once, bytes repeated or one number.
type rule int

const (
	once rule = iota
	many
	integer
)

type message struct {
	texts   map[uint64][]string
	numbers map[uint64]uint64
}

// parseMessage reads a protobuf message that may hold these fields and no others.
func parseMessage(data string, rules map[uint64]rule) (message, error) {
	got := message{texts: map[uint64][]string{}, numbers: map[uint64]uint64{}}
	rest := []byte(data)

	for len(rest) > 0 {
		tag, used := binary.Uvarint(rest)
		if used <= 0 {
			return got, badStd("holds a broken entry")
		}

		number, wire := tag>>wireBits, tag&wireMask
		want, known := rules[number]

		value, size := binary.Uvarint(rest[used:])
		if !known || size <= 0 {
			return got, badStd("holds an entry with a field it may not have")
		}

		rest = rest[used+size:]

		var err error

		rest, err = got.take(number, wire, want, value, rest)
		if err != nil {
			return got, err
		}
	}

	return got, nil
}

func (m message) take(number, wire uint64, want rule, value uint64, rest []byte) ([]byte, error) {
	_, seen := m.numbers[number]

	switch {
	case want == integer && wire == wireNumber && !seen:
		m.numbers[number] = value

		return rest, nil
	case want != integer && wire == wireBytes && value <= uint64(len(rest)) &&
		(want == many || len(m.texts[number]) == 0):
		m.texts[number] = append(m.texts[number], string(rest[:value]))

		return rest[value:], nil
	default:
		return nil, badStd("holds an entry with a field it may not have")
	}
}

func (m message) text(number uint64) string {
	if len(m.texts[number]) == 0 {
		return ""
	}

	return m.texts[number][0]
}

// stdContents holds what an unpacked library has and which blobs its entries name.
type stdContents struct {
	files map[string]int64
	named map[string]bool
	dir   string
}

// check wants entries of the toolchain's outputs, every blob they name at its size, no
// other blob, and the compiler the library was made with.
func (c *stdContents) check(compiler string) error {
	sum := strings.TrimPrefix(compiler, "sha256:")
	if !stdHex.MatchString(sum) {
		return badStd("has no compiler to match")
	}

	if _, ok := c.files[casName(sum)]; !ok {
		return badStd("was not made with this toolchain's compiler")
	}

	names := make([]string, 0, len(c.files))
	for name := range c.files {
		names = append(names, name)
	}

	slices.Sort(names)

	err := c.entries(names)
	if err != nil {
		return err
	}

	for _, name := range names {
		if strings.HasPrefix(name, "cas/") && !c.named[name] && name != casName(sum) {
			return badStd("holds " + name + ", which no entry names")
		}
	}

	return nil
}

// entries checks the ac files, which sort before all others.
func (c *stdContents) entries(names []string) error {
	if len(names) == 0 || !strings.HasPrefix(names[0], "ac/") {
		return badStd("holds no entry")
	}

	for _, name := range names {
		if !strings.HasPrefix(name, "ac/") {
			break
		}

		err := c.action(name)
		if err != nil {
			return err
		}
	}

	return nil
}

func casName(sum string) string { return path.Join("cas", sum[:2], sum) }

func (c *stdContents) read(name string) (string, error) {
	if c.files[name] > stdMessage {
		return "", badStd("holds an entry that is too large")
	}

	full := filepath.Join(c.dir, filepath.FromSlash(name))

	data, err := os.ReadFile(full) //nolint:gosec // a checked name in our own folder
	if err != nil {
		return "", stdUnwritable(full, err)
	}

	return string(data), nil
}

func (c *stdContents) action(name string) error {
	data, err := c.read(name)
	if err != nil {
		return err
	}

	result, err := parseMessage(data, map[uint64]rule{
		resultFile: many, resultFolder: many, resultStdout: once, resultStderr: once,
	})
	if err != nil {
		return err
	}

	err = c.silent(slices.Concat(result.texts[resultStdout], result.texts[resultStderr]))
	if err != nil {
		return err
	}

	paths := map[string]bool{}

	for _, one := range result.texts[resultFile] {
		err = c.output(one, paths, fileDigest, fileExecutable)
		if err != nil {
			return err
		}
	}

	for _, one := range result.texts[resultFolder] {
		err = c.output(one, paths, folderTree, folderSorted)
		if err != nil {
			return err
		}
	}

	if len(paths) == 0 {
		return badStd("holds an entry with no output")
	}

	return nil
}

// Bazel names the empty blob for an action that printed nothing.
func (c *stdContents) silent(streams []string) error {
	for _, stream := range streams {
		name, err := c.blob(stream)
		if err != nil {
			return err
		}

		if name != "" {
			return badStd("holds an entry of an action that printed output")
		}
	}

	return nil
}

// output checks one output file or folder of an entry.
func (c *stdContents) output(data string, paths map[string]bool, digest, flag uint64) error {
	got, err := parseMessage(data, map[uint64]rule{outputPath: once, digest: once, flag: integer})
	if err != nil {
		return err
	}

	name := got.text(outputPath)
	if !stdOutput.MatchString(name) || path.Clean(name) != name || paths[name] {
		return badStd("holds an entry with the output " + strconv.Quote(name))
	}

	paths[name] = true

	blob, err := c.blob(got.text(digest))
	if err != nil || digest != folderTree {
		return err
	}

	return c.tree(blob)
}

// blob checks a digest against its cas file and gives the file's name, "" for the empty blob.
func (c *stdContents) blob(data string) (string, error) {
	got, err := parseMessage(data, map[uint64]rule{digestHash: once, digestSize: integer})
	if err != nil {
		return "", err
	}

	sum, size := got.text(digestHash), got.numbers[digestSize]
	if !stdHex.MatchString(sum) {
		return "", badStd("holds an entry with a broken digest")
	}

	if sum == emptyHash && size == 0 {
		return "", nil
	}

	name := casName(sum)

	held, ok := c.files[name]
	if !ok || uint64(held) != size { //nolint:gosec // a file's size is never negative
		return "", badStd("lacks " + name + " at the size an entry names")
	}

	c.named[name] = true

	return name, nil
}

func (c *stdContents) tree(name string) error {
	if name == "" {
		return badStd("holds an empty output folder")
	}

	data, err := c.read(name)
	if err != nil {
		return err
	}

	got, err := parseMessage(data, map[uint64]rule{treeRoot: once, treeChild: many})
	if err != nil {
		return err
	}

	for _, directory := range slices.Concat(got.texts[treeRoot], got.texts[treeChild]) {
		err = c.directory(directory)
		if err != nil {
			return err
		}
	}

	return nil
}

func (c *stdContents) directory(data string) error {
	got, err := parseMessage(data, map[uint64]rule{directoryFile: many, directoryDir: many})
	if err != nil {
		return err
	}

	names := map[string]bool{}

	for _, file := range got.texts[directoryFile] {
		err = c.node(file, names,
			map[uint64]rule{nodeName: once, nodeDigest: once, fileExecutable: integer})
		if err != nil {
			return err
		}
	}

	for _, folder := range got.texts[directoryDir] {
		err = c.node(folder, names, map[uint64]rule{nodeName: once, nodeDigest: once})
		if err != nil {
			return err
		}
	}

	return nil
}

// node checks one name in a folder. A folder's own digest has no blob of its own.
func (c *stdContents) node(data string, names map[string]bool, rules map[uint64]rule) error {
	got, err := parseMessage(data, rules)
	if err != nil {
		return err
	}

	name := got.text(nodeName)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || names[name] {
		return badStd("holds a folder with the name " + strconv.Quote(name))
	}

	names[name] = true

	if _, file := rules[fileExecutable]; !file {
		return nil
	}

	_, err = c.blob(got.text(nodeDigest))

	return err
}
