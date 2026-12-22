package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/root"
)

const (
	rootPath  = "internal/root/root.json"
	servedURL = fetch.DefaultFilesURL + "/root.json"
	maxRoot   = 1 << 16
)

var (
	errNotAbove  = errors.New("the version of a new root file must be higher")
	errNotServed = errors.New("the release does not build in the served root file")
)

func fetchServed(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, servedURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("served root file: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("served root file: %w", err)
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // nothing left to do with it

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s answered %d", errNotServed, servedURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRoot))
	if err != nil {
		return nil, fmt.Errorf("served root file: %w", err)
	}

	return body, nil
}

// The version is only compared here: rtly itself checks the signatures.
func versionOf(data []byte) (int, error) {
	var file root.File

	line, _, _ := bytes.Cut(data, []byte("\n"))

	err := json.Unmarshal(line, &file)
	if err != nil {
		return 0, fmt.Errorf("root file version: %w", err)
	}

	return file.Version, nil
}

// rtly refuses a second file under a version it has seen, so even a re-signed one needs a higher version.
func above(version int, others ...[]byte) error {
	for _, data := range others {
		seen, err := versionOf(data)
		if err != nil {
			return err
		}

		if version <= seen {
			return fmt.Errorf("%w than %d, not %d", errNotAbove, seen, version)
		}
	}

	return nil
}

func aboveTheRootFiles(ctx context.Context, version int) error {
	served, err := fetchServed(ctx)
	if err != nil {
		return err
	}

	return above(version, root.Live(), served)
}

// The binaries of a tag carry that tag's root file, so that is the one held against the served file.
func (s *signing) servedIsBuiltIn(ctx context.Context, tag string) error {
	built, err := s.run(ctx, "api", "repos/"+releaseRepo+"/contents/"+rootPath+"?ref="+tag,
		"-H", "Accept: application/vnd.github.raw+json")
	if err != nil {
		return err
	}

	served, err := s.served(ctx)
	if err != nil {
		return err
	}

	if bytes.Equal(built, served) {
		return nil
	}

	inTag, err := versionOf(built)
	if err != nil {
		return err
	}

	online, err := versionOf(served)
	if err != nil {
		return err
	}

	return fmt.Errorf("%w: %s", errNotServed, advice(tag, inTag, online))
}

func advice(tag string, inTag, online int) string {
	switch {
	case inTag > online:
		return fmt.Sprintf("%s has version %d, newer than the served version %d: "+
			"serve the new file first, then release", tag, inTag, online)
	case inTag < online:
		return fmt.Sprintf("the served version %d is newer than version %d in %s: "+
			"put the served file in %s, merge it and tag a new release", online, inTag, tag, rootPath)
	default:
		return fmt.Sprintf("%s and the served file differ under version %d: "+
			"serve the file of the tag, or sign a higher version and release that", tag, inTag)
	}
}
