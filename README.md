<!-- markdownlint-disable MD033 -- centred header needs inline HTML -->
<h1 align="center">
  <img src=".github/logo.svg" width="72" alt="Rattlery"><br>
  rtly
</h1>

<p align="center">The package manager for Rattle, like pip, uv or cargo: install, update and manage packages and their dependencies with a lockfile, offline cache and Bazel support, and publish your own. Every download is checked against a signed public log.</p>

<p align="center">
  <a href="https://github.com/rattlery/rtly/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/ci.yml?branch=main&style=flat&label=CI"></a>
  <a href="https://github.com/rattlery/rtly/releases"><img alt="Release" src="https://img.shields.io/github/v/release/rattlery/rtly?style=flat&label=release"></a>
  <a href="LICENSE"><img alt="Licence" src="https://img.shields.io/badge/licence-Apache--2.0-blue?style=flat"></a>
  <a href="https://rattlery.dev"><img alt="rattlery.dev" src="https://img.shields.io/badge/rattlery.dev-open-15231D?style=flat"></a>
</p>

rtly is the package manager for [Rattle](https://github.com/anthropics/rattle), like pip, uv or cargo. It installs, updates and manages packages and their dependencies from [Rattlery](https://rattlery.dev), records them in `rtly.lock` and checks every download against the hub's signed log. It works offline from its cache, pins the Rattle toolchain, writes the Bazel lines for you and publishes your own packages from your laptop or CI.

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

Or with Homebrew. The tap is `rattlery/tap`:

```sh
# Apple silicon macOS and Linux (x86-64 and arm64). Intel Macs are not supported.
brew install rattlery/tap/rtly
brew upgrade rtly            # update it later
```

For Claude desktop, open the `.mcpb` file for your system from the [latest release](https://github.com/rattlery/rtly/releases/latest). It runs `rtly mcp`.

| System | rtly: add, update, verify | Rattle toolchain: build, prove, publish |
| --- | --- | --- |
| Linux x86-64 | Yes | Yes, with a CPU that has AVX2 |
| Linux arm64 | Yes | No |
| macOS, Apple silicon | Yes | No |
| macOS, Intel | No | No |
| Windows x86-64 | Yes | No |

Install the Rattle toolchain with rtly:

```sh
# x86-64 Linux and a CPU with AVX2. The toolchain does not run on macOS or Windows.
rtly toolchain install
```

Every release archive carries signed build provenance. Check one with `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Use

```sh
rtly init                    # start from an existing project
rtly search json             # find packages
rtly add rattlery/json       # add, lock and install
rtly update                  # move to the newest versions
rtly verify                  # check installed packages against the log
rtly publish                 # sign and publish your package
rtly sign                    # sign a built archive offline, to publish from CI
```

AI assistants can use rtly over MCP: run `rtly mcp` as a stdio server. In Claude Code: `claude mcp add rtly -- rtly mcp`.

[Usage](docs/usage.md) · [Publishing](docs/publishing.md) · [Witnesses](docs/witnesses.md) · [Docs](https://rattlery.dev/install) · [Why Rattlery](https://rattlery.dev/why) · [Security policy](.github/SECURITY.md)

Licensed under Apache-2.0.
