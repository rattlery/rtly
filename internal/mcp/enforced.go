package mcp

import (
	"context"
	"errors"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/sync/errgroup"
)

const (
	rechecked = "rechecked"
	noteReads = 4
)

func (s *Server) unsigned(ctx context.Context, full, version string) bool {
	ctx, cancel := context.WithTimeout(ctx, fetch.UnsignedWait)
	defer cancel()

	_, err := s.get(ctx, "/v0/packages/"+full+"/"+version+"/recheck/signed", maxBody)

	return errors.As(err, new(absent))
}

func publisherTier(via any) string {
	switch via {
	case "import":
		return fetch.TierImported
	case "ci":
		return fetch.TierCIBuilt
	}

	return fetch.TierSigned
}

func partly(row map[string]any) bool {
	tier := str(row["tier"])

	return tier != "" && tier != "proved"
}

func lower(row map[string]any) {
	if row["trust_tier"] == fetch.TierRechecked && partly(row) {
		row["trust_tier"] = publisherTier(row["via"])
	}
}

func (s *Server) noteVersions(ctx context.Context, full string, doc map[string]any) {
	versions, ok := array(doc["versions"])
	if !ok {
		versions = []any{doc}
	}

	var asks errgroup.Group

	asks.SetLimit(noteReads)

	for _, each := range versions {
		version := object(each)
		number := str(version["version"])
		lower(version)

		if version["trust_tier"] != fetch.TierRechecked || number == "" {
			continue
		}

		asks.Go(func() error {
			if s.unsigned(ctx, full, number) {
				version["trust_tier"] = publisherTier(version["via"])
				version["recheck_note"] = fetch.TierRechecked + " " + fetch.UnsignedNote
			}

			return nil
		})
	}

	_ = asks.Wait() //nolint:errcheck // a note has no failure
}

func (s *Server) noteSearch(ctx context.Context, doc map[string]any) {
	found, _ := array(doc["packages"])

	var asks errgroup.Group

	asks.SetLimit(noteReads)

	for _, each := range found {
		row := object(each)
		check := object(row["latest_recheck"])
		latest := str(row["latest"])
		full := lock.Moved(str(row["owner"]) + "/" + str(row["name"]))
		lower(row)

		// Absent from a hub that does not say it.
		signed, told := check["signed"].(bool)
		if check["status"] != rechecked || latest == "" || partly(row) || signed {
			continue
		}

		asks.Go(func() error {
			if told || s.unsigned(ctx, full, latest) {
				row["recheck_note"] = fetch.TierRechecked + " " + fetch.UnsignedNote
			}

			return nil
		})
	}

	_ = asks.Wait() //nolint:errcheck // a note has no failure
}
