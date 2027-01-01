#!/usr/bin/env bash
set -u
cd "$GITHUB_WORKSPACE"
antt help || true
python3 rtly/.github/probe/lsp.py "$GITHUB_WORKSPACE/core/twin"
