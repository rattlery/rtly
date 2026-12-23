package main

import (
	"bytes"
	"context"
	"strings"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/say"
)

const (
	kindDirect     = "direct"
	kindTransitive = "transitive"
)

type listRow struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	License   string `json:"license"`
	Installed bool   `json:"installed"`
}

func listRows(got *graph.Graph) []listRow {
	rows := make([]listRow, 0, len(got.Nodes))

	for _, name := range sortedNames(*got) {
		node := got.Nodes[name]

		kind := kindTransitive
		if got.Direct(name) {
			kind = kindDirect
		}

		rows = append(rows, listRow{
			Name: name, Version: node.Version, Kind: kind, Installed: node.Installed,
			License: graph.License(".", name, node.Version),
		})
	}

	return rows
}

func listCmd(_ context.Context, deps env, args []string) error {
	if len(args) > 0 {
		entry, _ := docFor(cmdList)

		return usageError(extraMessage(entry))
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	rows := listRows(&got)
	deps.put(packagesKey, rows)

	if deps.replying() {
		return nil
	}

	if len(rows) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: %s.\n", noLockHint)

		return nil
	}

	table := [][]string{{"Package", "Version", "Kind", "License"}}

	for _, row := range rows {
		license := row.License
		if !row.Installed {
			license = "unknown: run rtly fetch"
		}

		table = append(table, []string{row.Name, row.Version, row.Kind, license})
	}

	say.Printf(deps.stdout, "%s", columns(table))

	return nil
}

const columnGap = 2

func columns(table [][]string) string {
	var widths []int

	for _, row := range table {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}

			widths[i] = max(widths[i], len(cell))
		}
	}

	out := make([]byte, 0, len(table))

	for _, row := range table {
		var line []byte

		for i, cell := range row {
			line = append(line, cell+strings.Repeat(" ", widths[i]-len(cell)+columnGap)...)
		}

		out = append(append(out, bytes.TrimRight(line, " ")...), '\n')
	}

	return string(out)
}
