package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/mod/sumdb/tlog"
)

const (
	kindRelease  = "release"
	sumsFile     = "checksums.txt"
	sumsPrefix   = "sha256:"
	releaseLimit = 1 << 20
)

var releaseWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type Release struct {
	Name    string
	Version string
	base    string
	Sums    []byte
	Index   int64
}

type releaseInfo struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Checksums string `json:"checksums"`
	Index     int64  `json:"index"`
}

type releaseLine struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Checksums string `json:"checksums"`
	Time      string `json:"time"`
}

func (r *Release) FileURL(file string) string {
	return r.base + "/" + file
}

func (c *Client) Release(ctx context.Context, dir, name string) (Release, error) {
	var none Release

	body, err := c.get(ctx, c.hub("/v0/releases/"+url.PathEscape(name)), releaseLimit)
	if err != nil {
		return none, err
	}

	var info releaseInfo

	err = json.Unmarshal(body, &info)
	if err != nil {
		return none, fmt.Errorf(
			"%w: the release answer is not in the expected form: %w",
			ErrVerify,
			err,
		)
	}

	if info.Name != name || !releaseWord.MatchString(info.Version) || info.Index < 0 {
		return none, fmt.Errorf(
			"%w: the release answer names %q %q",
			ErrVerify,
			info.Name,
			info.Version,
		)
	}

	err = c.checkReleaseEntry(ctx, dir, &info)
	if err != nil {
		return none, err
	}

	rel := Release{
		Name:    info.Name,
		Version: info.Version,
		Sums:    nil,
		Index:   info.Index,
		base:    strings.TrimRight(c.FilesURL, "/") + "/r/" + info.Name + "/" + info.Version,
	}

	rel.Sums, err = c.get(ctx, rel.FileURL(sumsFile), releaseLimit)
	if err != nil {
		return none, err
	}

	sum := sha256.Sum256(rel.Sums)
	if sumsPrefix+hex.EncodeToString(sum[:]) != info.Checksums {
		return none, fmt.Errorf("%w: %s does not match the logged release", ErrVerify, sumsFile)
	}

	return rel, nil
}

func (c *Client) checkReleaseEntry(ctx context.Context, dir string, info *releaseInfo) error {
	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return err
	}

	line, err := c.loggedLine(ctx, point, info.Index)
	if err != nil {
		return err
	}

	var entry releaseLine

	err = json.NewDecoder(bytes.NewReader(line)).Decode(&entry)
	if err != nil {
		return fmt.Errorf("%w: entry is not in the expected form: %w", ErrVerify, err)
	}

	if entry.Kind != kindRelease || entry.Name != info.Name || entry.Version != info.Version ||
		entry.Checksums != info.Checksums {
		return fmt.Errorf("%w: the log entry does not match the release", ErrVerify)
	}

	return nil
}

func (c *Client) loggedLine(ctx context.Context, point checkpoint, index int64) ([]byte, error) {
	if index < 0 || index >= point.size {
		return nil, fmt.Errorf("%w: log index %d is beyond the checkpoint", ErrVerify, index)
	}

	record, err := c.get(ctx, c.hub("/log/entries/"+strconv.FormatInt(index, 10)), maxSmall)
	if err != nil {
		return nil, err
	}

	line, err := c.openRecord(record)
	if err != nil {
		return nil, err
	}

	proof, err := c.proof(ctx, index, point.size)
	if err != nil {
		return nil, err
	}

	err = tlog.CheckRecord(proof, point.size, point.root, index, tlog.RecordHash(record))
	if err != nil {
		return nil, fmt.Errorf("%w: inclusion proof: %w", ErrVerify, err)
	}

	return line, nil
}
