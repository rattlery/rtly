package judge

import (
	"context"
	"slices"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

type Judged struct {
	RecheckErr error
	// Rechecked says that the checker's verdict counted.
	Rechecked bool
	// NoneProved says that the signed claims prove nothing.
	NoneProved bool
}

// Calls judges the calls of one locked package as rtly audit shows them.
func Calls(
	ctx context.Context, client *fetch.Client, dir string, used *calls.Used, row *lock.Package,
) (Judged, error) {
	var out Judged

	spec, res, err := locked(used.Name, used.Version, row)
	if err != nil {
		return out, err
	}

	got, err := client.VerifiedClaims(ctx, dir, spec, res)
	if err != nil {
		return out, err //nolint:wrapcheck // worded by fetch
	}

	used.Judge(got.Properties)

	open := func(one claims.Property) bool { return one.Status != diff.StatusProved }
	out.NoneProved = !slices.ContainsFunc(
		got.Properties,
		func(one claims.Property) bool { return !open(one) },
	)

	if !slices.ContainsFunc(got.Properties, open) {
		return out, nil
	}

	proved, err := client.ProvedByRecheck(ctx, dir, spec, res)
	out.RecheckErr = err

	if len(proved) > 0 {
		CountRechecked(used, got.Properties, proved)

		out.Rechecked = true
	}

	return out, nil
}

func locked(name, version string, row *lock.Package) (fetch.Spec, *fetch.Result, error) {
	spec, err := fetch.ParseSpec(name + "@" + version)

	res := &fetch.Result{Package: *row, Tier: "", TrustTier: "", Imported: false}

	return spec, res, err //nolint:wrapcheck // worded by fetch
}

// CountRechecked marks the functions that are proved only once the verdict's properties count.
func CountRechecked(used *calls.Used, claimed []claims.Property, proved map[string]bool) {
	published := map[string]bool{}
	for _, item := range used.Functions {
		published[item.Name] = item.Contract == calls.Proved
	}

	merged := slices.Clone(claimed)
	for idx := range merged {
		if proved[merged[idx].Name] {
			merged[idx].Status = diff.StatusProved
		}
	}

	used.Judge(merged)

	for idx := range used.Functions {
		item := &used.Functions[idx]
		item.Rechecked = item.Contract == calls.Proved && !published[item.Name]
	}
}

// ContractWord is the contract of a function in the words of rtly audit.
func ContractWord(used *calls.Used, item *calls.Function) string {
	switch {
	case item.Rechecked:
		return ByRecheck
	case used.Unlisted && item.Contract == calls.Written:
		return NotYet
	}

	return item.Contract
}
