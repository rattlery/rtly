<!-- markdownlint-disable MD033 -- centred header needs inline HTML -->
<h1 align="center">
  <img src=".github/logo.svg" width="72" alt="Rattlery"><br>
  rtly
</h1>

<p align="center">The package manager and package registry for Rattle, Anthropic's programming language. Find, add, update and publish Rattle packages, like pip, uv or cargo.</p>

<p align="center">
  <a href="https://github.com/rattlery/rtly/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/ci.yml?branch=main&style=flat&label=CI"></a>
  <a href="https://github.com/rattlery/rtly/releases"><img alt="Release" src="https://img.shields.io/github/v/release/rattlery/rtly?style=flat&label=release"></a>
  <a href="LICENSE"><img alt="Licence" src="https://img.shields.io/badge/licence-Apache--2.0-blue?style=flat"></a>
  <a href="https://rattlery.dev"><img alt="rattlery.dev" src="https://img.shields.io/badge/rattlery.dev-open-15231D?style=flat"></a>
</p>

rtly is the package manager for [Rattle](https://github.com/anthropics/rattle), Anthropic's proved programming language. [Rattlery](https://rattlery.dev) is its package registry, with more than 150 Rattle packages. Rattle itself ships without a package registry, so Rattlery is an independent one. rtly installs, updates and publishes packages, records them in `rtly.lock` and checks every download against the registry's signed log. It works offline from its cache, pins the Rattle toolchain and writes the Bazel lines for you. New to it? Read the [getting-started guide](https://rattlery.dev/getting-started).

## Add a Rattle library to your project

```sh
rtly search json
rtly add github.com/rattlery/json
```

In a folder with `MODULE.bazel`, this also writes the `bazel_dep` line. [All packages](https://rattlery.dev/search)

## Publish your Rattle library

From any system, with GitHub Actions or GitLab CI doing the proof:

```sh
rtly init --ci
git add -A
git commit -m "Publish from CI"
git push
git tag v0.1.0
git push origin v0.1.0
```

The tag is the version in `rattlery.json`. From GitHub Actions there is no token to store. Others then add your library with `rtly add github.com/<owner>/<name>`. [How to publish a Rattle package](https://rattlery.dev/guides/publish)

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh    # Linux and macOS
brew install rattlery/tap/rtly                     # or with Homebrew
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

rtly runs on Linux (x86-64 and arm64), Apple silicon macOS and x86-64 Windows. Building, proving and publishing need x86-64 Linux with AVX2, where rtly fetches the compiler when it is missing. Every release since 0.8.0 is signed with our post-quantum root key, and `rtly self update` checks that signature before it replaces anything. Each one also carries signed build provenance: `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Use

A package name is its full source address, such as [`github.com/rattlery/hex`](https://rattlery.dev/packages/github.com/rattlery/hex).

```sh
rtly init                          # start from an existing project
rtly docs github.com/rattlery/hex  # read its API and proof status
rtly add github.com/rattlery/hex --to //:app   # and put it in the deps of that target
rtly remove github.com/rattlery/hex   # drop it again
rtly tidy                          # packages nothing in the project names
rtly override github.com/rattlery/hex ../hex   # build it from a local folder
rtly run github.com/acme/widgets   # run a package's program without installing it
rtly new myapp                     # start a project that uses packages
rtly outdated                      # list newer versions
rtly update                        # move to newer versions inside your ranges
rtly audit                         # find yanked, deprecated and advised versions
rtly verify                        # check installed packages against the log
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
