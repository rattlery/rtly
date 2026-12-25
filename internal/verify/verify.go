// Package verify re-checks every row of rtly.lock against the hub.
package verify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// ErrUnchecked says that no row failed, but not everything could be checked.
var ErrUnchecked = errors.New("not checked")

type unchecked struct{ error }

func (u unchecked) Unwrap() error { return u.error }

func (unchecked) Is(target error) bool { return target == ErrUnchecked }

// PartialError is an offline run that could check only some rows in full.
type PartialError struct {
	Left           []string
	Checked, Total int
}

func (p *PartialError) Error() string {
	return fmt.Sprintf("offline, not checked for %d of %d packages: %s. Not asked either: newer "+
		"log state, disputes, yanks, advisories and revoked keys. Once online, run: rtly verify",
		p.Total-p.Checked, p.Total, strings.Join(p.Left, ", "))
}

func (*PartialError) Is(target error) bool { return target == ErrUnchecked }

func (*PartialError) Unwrap() error { return fetch.ErrNetwork }

func All(ctx context.Context, hubURL, dir string, notes io.Writer) error {
	client, err := fetch.New(hubURL)
	if err != nil {
		return fmt.Errorf("client: %w", err)
	}

	client.Notes = notes
	client.Reuse = true
	client.SumsUp = true

	return AllWith(ctx, client, dir)
}

func AllWith(ctx context.Context, client *fetch.Client, dir string) error {
	file, err := lock.Read(dir)
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	// A mistake in rtly.toml is said once, not once for each package.
	_, err = fetch.LoadPolicy(dir)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	client.WarmArchives(ctx, dir, fetch.LockSpecs(file.Packages))

	var failed []error

	var missed error

	partial := 0

	for _, row := range file.Packages {
		before := client.LeftOut()

		bad, doubt, err := checkRow(ctx, client, dir, &row)
		if err != nil {
			return err
		}

		failed = append(failed, bad...)
		missed = cmp.Or(missed, doubt)

		if client.LeftOut() != before {
			partial++
		}
	}

	warnOverrides(client.Notes, dir, file)

	pins := bazel.Check(dir, file)
	if pins != nil {
		failed = append(failed, fetch.Fail(fetch.ErrVerify, pins.Error()))
	}

	if len(failed) == 0 && partial > 0 {
		return &PartialError{
			Checked: len(file.Packages) - partial, Total: len(file.Packages), Left: client.Kinds(),
		}
	}

	return outcome(failed, missed)
}

// checkRow gives what fails the row, what could not be asked of it, and what stops the run.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func checkRow(
	ctx context.Context, client *fetch.Client, dir string, row *lock.Package,
) ([]error, error, error) {
	var failed []error

	err := row1(ctx, client, dir, row)
	if err != nil {
		if !errors.Is(err, fetch.ErrVerify) && !errors.Is(err, fetch.ErrNotInstalled) {
			return nil, nil, err
		}

		failed = append(failed, labelled(row, err))
	}

	doubt := doubted(ctx, client, row)

	err = client.RefuseDisputed(ctx, dir, row.Name, row.Version)
	if err != nil {
		failed = append(failed, err)
	}

	return failed, doubt, nil
}

func outcome(failed []error, missed error) error {
	if len(failed) > 0 {
		return errors.Join(failed...)
	}

	return missed
}

func doubted(ctx context.Context, client *fetch.Client, row *lock.Package) error {
	err := warnDoubts(ctx, client, row)
	if err == nil || client.Offline {
		return nil
	}

	return unchecked{
		fmt.Errorf("could not check %s@%s for a dispute: %w", row.Name, row.Version, err),
	}
}

func warnDoubts(ctx context.Context, client *fetch.Client, row *lock.Package) error {
	doubts, err := client.Doubts(ctx, row.Name, row.Version)
	if client.Notes == nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	for _, doubt := range doubts {
		say.Printf(client.Notes, "Warning: %s@%s is %s\n", row.Name, row.Version, doubt)
	}

	if err != nil && !client.Offline {
		say.Printf(client.Notes, "Warning: could not check %s@%s for a dispute. "+
			"Run rtly audit to check again.\n", row.Name, row.Version)
	}

	return err //nolint:wrapcheck // worded by fetch
}

// WarnSkipped says where MODULE.bazel makes Bazel skip or replace a locked package.
func WarnSkipped(out io.Writer, dir string, file lock.File) {
	warnOverrides(out, dir, file)

	err := bazel.Check(dir, file)
	if err != nil {
		say.Printf(out, "Warning: %s. Bazel may build something else than rtly checks.\n", err)
	}
}

func warnOverrides(out io.Writer, dir string, file lock.File) {
	if out == nil {
		return
	}

	for _, override := range bazel.Overrides(dir, file) {
		say.Printf(out, "Warning: MODULE.bazel has a %s: "+
			"Bazel may build something else than rtly checks.\n", override)
	}

	lifted := fetch.BuiltHigher(dir, file)
	for i := range lifted {
		row, ask := &lifted[i].Row, lifted[i].Ask
		say.Printf(
			out,
			"Warning: Bazel builds %s %s and not %s from rtly.lock, since %s: run rtly lock.\n",
			row.Name,
			ask.Version,
			row.Version,
			ask,
		)
	}
}

func offLog(
	ctx context.Context,
	client *fetch.Client,
	dir string,
	row *lock.Package,
	installed string,
) error {
	if _, off := client.OffLog(ctx, dir, row); !off {
		return nil
	}

	kind := fetch.ErrVerify
	if missing(installed) {
		kind = fetch.ErrNotInstalled
	}

	return offLogError{fetch.Fail(kind, fetch.OffLogText(row))}
}

func missing(folder string) bool {
	info, err := os.Stat(folder)

	return err != nil || !info.IsDir()
}

type offLogError struct{ error }

func (o offLogError) Unwrap() error { return o.error }

func labelled(row *lock.Package, err error) error {
	if errors.As(err, new(offLogError)) {
		return err
	}

	if errors.Is(err, fetch.ErrNotInstalled) {
		return fmt.Errorf("%s@%s %w", row.Name, row.Version, err)
	}

	return fmt.Errorf("%s@%s: %w", row.Name, row.Version, err)
}

func row1(ctx context.Context, client *fetch.Client, dir string, row *lock.Package) error {
	spec, err := fetch.ParseSpec(row.Name)
	if err != nil {
		return fmt.Errorf("%w: %w", fetch.ErrVerify, err)
	}

	hexSum := strings.TrimPrefix(row.SHA256, "sha256:")

	installed := filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, row.Version)

	err = offLog(ctx, client, dir, row, installed)
	if err != nil {
		return err
	}

	if missing(installed) {
		return fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrNotInstalled, "is not installed: run rtly fetch")
	}

	data, err := archiveOf(ctx, client, installed, hexSum)
	if err != nil {
		return err
	}

	size := int64(len(data))
	if data == nil {
		size = -1
	}

	want := &fetch.Want{
		Spec:    spec,
		Version: row.Version,
		SHA256:  hexSum,
		Size:    size,
		Index:   row.Index,
	}

	err = checkLog(ctx, client, dir, want)
	if err != nil {
		return err
	}

	err = client.SameForBazel(ctx, dir, row)
	if err != nil {
		return fmt.Errorf("bazel: %w", err)
	}

	if size >= 0 && !fetch.SameSource(installed, data) {
		return differ()
	}

	return nil
}

// archiveOf downloads the archive or, offline without it, writes it again from the installed files.
func archiveOf(
	ctx context.Context, client *fetch.Client, installed, hexSum string,
) ([]byte, error) {
	data, err := fetch.Download(ctx, client, hexSum)
	if client.Offline && errors.Is(err, fetch.ErrNetwork) {
		return repacked(installed, hexSum)
	}

	if err != nil {
		return nil, during("download", err)
	}

	return data, nil
}

func checkLog(ctx context.Context, client *fetch.Client, dir string, want *fetch.Want) error {
	_, err := client.CheckLog(ctx, dir, want)
	if client.Offline && errors.Is(err, fetch.ErrNotSaved) {
		client.NotCheckedf("log proofs and signatures",
			"the log proof, publisher signature and countersignature of %s@%s "+
				"(run rtly verify once online)", want.Spec.Full(), want.Version)

		return nil
	}

	if err != nil {
		return during("log", err)
	}

	return nil
}

func repacked(installed, hexSum string) ([]byte, error) {
	data := fetch.Repacked(installed, hexSum)
	if data != nil {
		return data, nil
	}

	return nil, fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrVerify,
		"installed files differ from the sha256 in rtly.lock: run rtly fetch once online",
	)
}

// Changed reports installed files that differ. A row whose archive cannot be read is left to All.
func Changed(
	ctx context.Context,
	client *fetch.Client,
	row *lock.Package,
	installed string,
) (bool, error) {
	data, err := fetch.Download(ctx, client, strings.TrimPrefix(row.SHA256, "sha256:"))
	if errors.Is(err, fetch.ErrVerify) {
		return false, nil
	}

	if err != nil {
		return false, during("download", err)
	}

	return !fetch.Installed(installed, data), nil
}

// A network error already names the host that failed, so it needs no step in front.
func during(step string, err error) error {
	if errors.Is(err, fetch.ErrNetwork) {
		return err
	}

	return fmt.Errorf("%s: %w", step, err)
}

func differ() error {
	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrVerify, "installed files differ from the logged archive: run rtly fetch")
}
