<!-- markdownlint-disable MD033 -- centred header needs inline HTML -->
<h1 align="center">
  <img src=".github/logo.svg" width="72" alt="Rattlery"><br>
  rtly
</h1>

<p align="center">The Rattlery client: add, verify and publish proved Rattle packages.</p>

<p align="center">
  <a href="https://github.com/rattlery/rtly/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/ci.yml?branch=main&style=flat&label=CI"></a>
  <a href="https://github.com/rattlery/rtly/releases"><img alt="Release" src="https://img.shields.io/github/v/release/rattlery/rtly?style=flat&label=release"></a>
  <a href="LICENSE"><img alt="Licence" src="https://img.shields.io/badge/licence-Apache--2.0-blue?style=flat"></a>
  <a href="https://rattlery.com"><img alt="rattlery.com" src="https://img.shields.io/badge/rattlery.com-open-15231D?style=flat"></a>
</p>

rtly installs [Rattle](https://github.com/anthropics/rattle) packages from [Rattlery](https://rattlery.com) and checks every one against the hub's signed log. It also signs and publishes your own package. Rattlery is independent and is not run by Anthropic.

## Install

```sh
curl -fsSL https://rattlery.com/install.sh | sh
```

```powershell
irm https://rattlery.com/install.ps1 | iex
```

## Use

```sh
rtly add rattlery/semver
rtly verify
rtly publish
```

`add`, `fetch` and `verify` run on Linux, macOS (Apple silicon) and Windows. `publish` runs on x86-64 Linux only.

[Docs](https://rattlery.com/install) · [Why Rattlery](https://rattlery.com/why) · [Security policy](.github/SECURITY.md)

Licensed under Apache-2.0.
