package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const (
	commandPlant = "rattlery.server.plantMistakes"
	nodePlanted  = "planted"
	keptPlanted  = "planted"
	plantFolder  = "plant"
	cargoOutput  = "target"
	filePerm     = 0o600
	copyDirPerm  = 0o700
	// between splits the file from the function in the name of what to plant in.
	between = "::"

	notClean = "Nothing was planted: the project does not check clean as it is."
	noMutant = "There is no sign, number or truth value in this body to change."
)

var errNoSuchFunction = errors.New("no such function with a contract in the project")

// planting is the last run of planted mistakes in one function.
type planting struct {
	At       time.Time      `json:"at"`
	Function string         `json:"function"`
	Said     string         `json:"said"`
	Results  []plantedState `json:"results"`
	Total    int            `json:"total"`
}

type plantedState struct {
	Was     string         `json:"was"`
	Now     string         `json:"now"`
	Verdict record.Verdict `json:"verdict"`
	Line    int            `json:"line"`
}

// plant puts one small mistake at a time into a copy of the project and checks each. The
// project itself is never written.
func (r *recorder) plant(ctx context.Context, raw json.RawMessage) (any, error) {
	args, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	file, function, _ := strings.Cut(args.Name, between)

	if why := r.blocked(args.Folder); why != "" {
		return nil, &Error{Code: codeInvalidParams, Message: why}
	}

	sources := r.sourcesNow(ctx, root)

	if !slices.Contains(record.Functions(file, sources[file]), function) {
		return nil, &Error{Code: codeInvalidParams, Message: errNoSuchFunction.Error()}
	}

	mutants := record.Mutants(file, sources[file], function)

	out := &planting{
		At: time.Now(), Function: args.Name, Said: "", Results: []plantedState{},
		Total: len(mutants),
	}

	r.inTurn(ctx, func(ctx context.Context) {
		failed := r.plantAll(ctx, root, file, sources, mutants, out)

		switch {
		case ctx.Err() != nil:
			out.Said = "Stopped before all were checked."
		case failed != nil:
			out.Said = failed.Error()
		default:
		}

		r.keepPlanted(root, out)
	})

	return out, nil
}

// blocked is why nothing is run, in the words of a check.
func (r *recorder) blocked(folder string) string {
	can := r.can(folder)

	switch {
	case !can.Linux:
		return noCheckSystem
	case !can.Trusted:
		return noCheckTrust + r.server.howToTrust()
	case !can.Toolchain:
		return noTools(noCheckTools, ", then save a file.")
	default:
		return ""
	}
}

// inTurn runs one planting alone. It ends one that still runs, as both write the same copy.
func (r *recorder) inTurn(asked context.Context, plant func(context.Context)) {
	ctx, stop := context.WithCancel(asked)
	defer stop()

	r.mu.Lock()
	if r.stop != nil {
		r.stop()
	}

	r.stop = stop
	r.mu.Unlock()

	r.turn.Lock()
	defer r.turn.Unlock()

	plant(ctx)
}

func (r *recorder) plantAll(
	ctx context.Context, root, file string, sources map[string]string,
	mutants []record.Mutant, out *planting,
) error {
	if len(mutants) == 0 {
		out.Said = noMutant

		return nil
	}

	copied, err := copyProject(root, sources)
	if err != nil {
		return err
	}

	report, err := r.checkCopy(ctx, root, copied)
	if err != nil {
		return err
	}

	if record.Judge(report) != record.Survived {
		out.Said = notClean

		return nil
	}

	target := filepath.Join(copied, filepath.FromSlash(file))

	for index := range mutants {
		one := &mutants[index]

		err = os.WriteFile(target, []byte(one.Text), filePerm)
		if err != nil {
			return fmt.Errorf("write the copy: %w", err)
		}

		report, err = r.checkCopy(ctx, root, copied)
		if err != nil {
			return err
		}

		out.Results = append(out.Results, plantedState{
			Was: one.Was, Now: one.Now, Line: one.Line, Verdict: record.Judge(report),
		})
		r.keepPlanted(root, out)
	}

	return nil
}

func (r *recorder) checkCopy(ctx context.Context, root, copied string) (*goals.Report, error) {
	if ctx.Err() != nil {
		return nil, fmt.Errorf("the planting ended: %w", ctx.Err())
	}

	var set CheckSettings
	if chosen := r.server.Chosen().Check; chosen != nil {
		set = *chosen
	}

	if set.Timeout > 0 {
		var done context.CancelFunc

		ctx, done = context.WithTimeout(ctx, time.Duration(set.Timeout)*time.Second)
		defer done()
	}

	said, err := r.run(ctx, root, copied, checkArgs(set)...)
	if err != nil {
		return nil, err
	}

	report := emptyReport()

	err = json.Unmarshal(said, &report) //nolint:musttag // rtly reads its own report
	if err != nil {
		return nil, fmt.Errorf("read the report: %w", err)
	}

	return &report, nil
}

// copyProject writes the project, with its sources as the editor has them, into a folder of
// its own. The folder stays the same, so that Bazel keeps what it built there.
func copyProject(root string, sources map[string]string) (string, error) {
	copied, err := record.Of(root).Folder(plantFolder)
	if err == nil {
		err = os.RemoveAll(copied)
	}

	if err == nil {
		err = os.MkdirAll(copied, copyDirPerm)
	}

	if err == nil {
		err = fillCopy(os.DirFS(root), copied, sources)
	}

	if err != nil {
		return "", fmt.Errorf("copy the project: %w", err)
	}

	return copied, nil
}

// fillCopy writes the project into a folder, and nothing outside it.
func fillCopy(from fs.FS, copied string, sources map[string]string) error {
	into, err := os.OpenRoot(copied)
	if err != nil {
		return err //nolint:wrapcheck // the caller says what it was doing
	}

	defer func() { _ = into.Close() }() //nolint:errcheck // nothing is left to write

	err = copyFiles(from, into)

	for name, text := range sources {
		if err == nil {
			err = into.WriteFile(name, []byte(text), filePerm)
		}
	}

	if err != nil {
		return fmt.Errorf("write the copy: %w", err)
	}

	return nil
}

// copyFiles copies the folders and plain files, and no links, version control or build output.
func copyFiles(from fs.FS, into *os.Root) error {
	//nolint:wrapcheck // the caller says what it was doing
	return fs.WalkDir(from, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		switch {
		case entry.IsDir() && leftOut(entry.Name()):
			return fs.SkipDir
		case entry.IsDir():
			return into.MkdirAll(name, copyDirPerm)
		case !entry.Type().IsRegular():
			return nil
		}

		body, err := fs.ReadFile(from, name)
		if err != nil {
			return err
		}

		return into.WriteFile(name, body, filePerm)
	})
}

func leftOut(folder string) bool {
	return folder == ".git" || folder == cargoOutput || strings.HasPrefix(folder, "bazel-")
}

func (r *recorder) keepPlanted(root string, out *planting) {
	err := record.Of(root).Save(keptPlanted, out)
	if err != nil {
		r.server.Notify(methodShowMessage, shownMessage{Type: logWarning, Message: err.Error()})
	}

	r.changed()
}

// mistakes shows the last planting, and offers one for each function of the file asked about.
func (r *recorder) mistakes(ctx context.Context, root, uri string) Node {
	out := row(nodePlanted, "Planted mistakes", "")

	var last planting

	found, err := record.Of(root).Load(keptPlanted, &last)

	switch {
	case err != nil:
		out.Detail = plain(err.Error())
	case found:
		out.Detail = plain(last.Function) + ", " + last.At.Format(recordTime) + ": " +
			strconv.Itoa(len(last.Results)) + " of " + strconv.Itoa(last.Total) + " checked"
		if last.Said != "" {
			out.Detail = plain(last.Function+", ") + plain(last.Said)
		}
	default:
	}

	for index, one := range last.Results {
		node := row(
			nodePlanted+":"+strconv.Itoa(index),
			plain("line "+strconv.Itoa(one.Line)+": "+one.Was+" made "+one.Now),
			string(one.Verdict),
		)
		name, _, _ := strings.Cut(last.Function, between)
		node.Open = r.place(root, name, one.Line)

		if one.Verdict == record.Survived {
			node.Icon = "warning"
		}

		out.Children = append(out.Children, node)
	}

	if path, ok := PathOf(uri); ok && isSource(path) {
		name := below(root, path)
		for _, function := range record.Functions(name, r.sourcesNow(ctx, root)[name]) {
			out.Acts = append(out.Acts, projectAct("Plant mistakes in "+plain(function),
				commandPlant, "", about(uri, name+between+function)))
		}
	}

	return out
}
