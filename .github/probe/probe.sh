#!/usr/bin/env bash
set -euo pipefail
cd "$GITHUB_WORKSPACE/rtly"
go build -o "$RUNNER_TEMP/rtly" ./cmd/rtly
python3 .github/probe/lsp.py "$RUNNER_TEMP/rtly" "$GITHUB_WORKSPACE/core/twin"
