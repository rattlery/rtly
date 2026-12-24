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

		if check["status"] != rechecked || latest == "" {
			continue
		}

		asks.Go(func() error {
			if s.unsigned(ctx, full, latest) {
				row["recheck_note"] = fetch.TierRechecked + " " + fetch.UnsignedNote
			}

			return nil
		})
	}

	_ = asks.Wait() //nolint:errcheck // a note has no failure
}
