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
  <a href="https://glama.ai/mcp/servers/rattlery/rtly"><img alt="rtly on Glama" src="https://glama.ai/mcp/servers/rattlery/rtly/badges/score.svg"></a>
</p>

rtly is the client of [Rattlery](https://rattlery.dev), a registry with more than 150 Rattle packages, our own and ones imported from public repositories. Rattlery is an independent registry, not affiliated with Anthropic. rtly records what you add in `rtly.lock`, checks every download against the registry's signed log, works offline from its cache and pins the [Rattle](https://github.com/anthropics/rattle) toolchain. New to it? Read the [getting-started guide](https://rattlery.dev/getting-started).

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh    # Linux and macOS
brew install rattlery/tap/rtly                     # or with Homebrew
nix profile install github:rattlery/rtly           # or with Nix
mise use -g github:rattlery/rtly                   # or with mise
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

```powershell
scoop bucket add rattlery https://github.com/rattlery/homebrew-tap    # or with Scoop
scoop install rattlery/rtly
```

rtly runs on Linux (x86-64 and arm64), macOS (Apple silicon and Intel) and x86-64 Windows. Building, proving and publishing need x86-64 Linux with AVX2, where rtly fetches the compiler when it is missing. Every release since 0.8.0 is signed with our post-quantum root key, and `rtly self update` checks that signature before it replaces anything. Each one also carries a signed record of how it was built: `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Add a Rattle library to your project

```sh
rtly search json
rtly add github.com/rattlery/json
```

In a folder with `MODULE.bazel`, this also writes the `bazel_dep` line. [All packages](https://rattlery.dev/search)

## Publish your Rattle library

From any system, with GitHub Actions or GitLab CI doing the proof. Neither needs a stored token.

In a repository with a remote and a `LICENSE` file, run these. Use the version rtly prints as the tag. A published version cannot be removed, only withdrawn with `rtly yank`.

```sh
rtly init --ci
rtly publish --dry-run
git add -A
git commit -m "Publish from CI"
git push
git tag vX.Y.Z    # X.Y.Z is the version rtly printed
git push origin vX.Y.Z
```

Others add your package by its address, such as `github.com/<owner>/<name>` or `gitlab.com/<group>/<project>`. [How to publish a Rattle package](https://rattlery.dev/guides/publish)

## Use

A package name is its full source address, such as [`github.com/rattlery/hex`](https://rattlery.dev/packages/github.com/rattlery/hex).

```sh
rtly docs github.com/rattlery/hex  # read its API and proof status
rtly add github.com/rattlery/hex --to //:app   # and put it in the deps of that target
rtly remove github.com/rattlery/hex   # drop it again
rtly new myapp --bin               # start a program of your own
rtly run                           # build and run it, in its folder
rtly build                         # or only build its executable file
rtly build --local-compiler        # only with a compiler you built, never ours
rtly test                          # run your project's tests and check its proofs
rtly check                         # build and check proofs, without tests
rtly toolchain std                 # take the ready-made standard library, in a Bazel project
rtly toolchain std off             # undo it; in a project that used it, remove the library for every project (rtly cache clean if it never did)
rtly tidy                          # list packages nothing uses
rtly outdated                      # list newer versions
rtly update                        # move to newer versions inside your ranges
rtly audit                         # find yanked, deprecated and advised versions
rtly bump patch                    # raise the version for a new release
```

[Every command](https://rattlery.dev/commands)

AI agents use rtly over MCP (Model Context Protocol). `rtly mcp install` registers it and adds the rtly skill in the agents on your machine, asking about each, and `rtly mcp remove` undoes it. Any MCP client can also run `rtly mcp` as a stdio server.

In Claude Code you can instead install the Claude Code plugin, which brings the rtly skill and the MCP server (install rtly first):\
`/plugin marketplace add rattlery/rtly`\
`/plugin install rtly@rattlery`

Requests to Rattlery name the rtly version, your system, the CI and the command. Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send only the version. [What rtly sends](docs/usage.md#what-rtly-sends) has the details.

[Usage](docs/usage.md) · [Publishing](docs/publishing.md) · [Witnesses](docs/witnesses.md) · [Docs](https://rattlery.dev/install) · [Why Rattlery](https://rattlery.dev/why) · [Security policy](.github/SECURITY.md)

Licensed under Apache-2.0.
