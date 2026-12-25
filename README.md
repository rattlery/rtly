<!-- markdownlint-disable MD033 -- centred header needs inline HTML -->
<h1 align="center">
  <img src=".github/logo.svg" width="72" alt="Rattlery"><br>
  rtly
</h1>

<p align="center">The package manager for Rattle, like pip, uv or cargo: install, update and manage packages and their dependencies with a lockfile, offline cache and Bazel support, and publish your own. rtly checks every download against a signed public log.</p>

<p align="center">
  <a href="https://github.com/rattlery/rtly/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/ci.yml?branch=main&style=flat&label=CI"></a>
  <a href="https://github.com/rattlery/rtly/releases"><img alt="Release" src="https://img.shields.io/github/v/release/rattlery/rtly?style=flat&label=release"></a>
  <a href="LICENSE"><img alt="Licence" src="https://img.shields.io/badge/licence-Apache--2.0-blue?style=flat"></a>
  <a href="https://rattlery.dev"><img alt="rattlery.dev" src="https://img.shields.io/badge/rattlery.dev-open-15231D?style=flat"></a>
</p>

rtly is the package manager for [Rattle](https://github.com/anthropics/rattle), like pip, uv or cargo. It installs, updates and manages [packages](https://rattlery.dev/search) and their dependencies from [Rattlery](https://rattlery.dev), records them in `rtly.lock` and checks every download against the hub's signed log. It works offline from its cache, pins the Rattle toolchain, writes the Bazel lines for you and publishes your own packages from your laptop or CI. New to it? Read the [getting-started guide](https://rattlery.dev/getting-started).

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh    # Linux and macOS
brew install rattlery/tap/rtly                     # or with Homebrew
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

rtly runs on Linux (x86-64 and arm64), Apple silicon macOS and x86-64 Windows. Building, proving and publishing need x86-64 Linux with AVX2, where rtly fetches the compiler when it is missing. On Windows or a Mac, `rtly init --ci` sets up publishing from CI. Every release since 0.8.0 is signed with our post-quantum root key, and `rtly self update` checks that signature before it replaces anything. Each one also carries signed build provenance: `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Use

A package name is its full source address, such as [`github.com/rattlery/hex`](https://rattlery.dev/packages/github.com/rattlery/hex).

```sh
rtly init                          # start from an existing project
rtly search json                   # find packages
rtly docs github.com/rattlery/hex  # read its API and proof status
rtly add github.com/rattlery/hex   # add, lock and install
rtly add github.com/rattlery/hex --to //:app   # and put it in the deps of that target
rtly remove github.com/rattlery/hex   # drop it again
rtly tidy                          # packages nothing in the project names
rtly override github.com/rattlery/hex ../hex   # build it from a local folder
rtly run github.com/acme/widgets   # run a package's program without installing it
rtly new myapp --bin               # start a program of your own
rtly run                           # build and run it, in its folder
rtly build                         # or only build its executable file
rtly outdated                      # list newer versions
rtly update                        # move to newer versions inside your ranges
rtly audit                         # find yanked, deprecated and advised versions
rtly verify                        # check installed packages against the log
rtly init --ci                     # set up publishing from CI, on any system
rtly bump patch                    # raise the version for a new release
rtly publish                       # sign and publish your package
rtly publish --all                 # publish every package of the repository
rtly self update                   # update rtly itself
rtly sign                          # sign a built archive offline, to publish from CI
```

AI assistants can use rtly over MCP: run `rtly mcp` as a stdio server. In Claude Code: `claude mcp add rtly -- rtly mcp`.

Or install the Claude Code plugin, which brings the rtly skill and the MCP server (install rtly first):\
`/plugin marketplace add rattlery/rtly`\
`/plugin install rtly@rattlery`

Requests to the hub name the rtly version, your system, the CI and the command. Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send only the version. [What rtly sends](docs/usage.md#what-rtly-sends) has the details.

[Usage](docs/usage.md) · [Publishing](docs/publishing.md) · [Witnesses](docs/witnesses.md) · [Docs](https://rattlery.dev/install) · [Why Rattlery](https://rattlery.dev/why) · [Security policy](.github/SECURITY.md)

Licensed under Apache-2.0.
