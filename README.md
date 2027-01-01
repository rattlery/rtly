<!-- markdownlint-disable MD033 MD041 -- the centred header needs inline HTML -->
<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/wordmark-dark.svg">
    <img src=".github/wordmark-light.svg" width="295" alt="Rattlery">
  </picture>
</h1>

<p align="center"><strong>Find Rattle packages, see what each function is proved to do, and add them with one command. Rattlery proves each new version again on <a href="https://rattlery.dev/recheck">its own builder</a>.</strong><br>
<code>rtly</code> is the package manager for <a href="https://github.com/anthropics/rattle">Rattle</a>, Anthropic's proved programming language, like cargo for Rust.</p>

<p align="center">
  <a href="https://github.com/rattlery/rtly/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/ci.yml?branch=main&style=flat&label=CI"></a>
  <a href="https://github.com/rattlery/rtly/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/rattlery/rtly?style=flat&label=release"></a>
  <a href="#install"><img alt="Homebrew" src="https://img.shields.io/badge/Homebrew-rattlery%2Ftap-2f6f4e?style=flat&logo=homebrew&logoColor=white"></a>
  <a href="https://registry.modelcontextprotocol.io/?q=dev.rattlery"><img alt="MCP registry" src="https://img.shields.io/badge/MCP%20registry-dev.rattlery%2Frtly-2f6f4e?style=flat"></a><br>
  <a href="go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/rattlery/rtly?style=flat&logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="Licence" src="https://img.shields.io/badge/licence-Apache--2.0-blue?style=flat"></a>
  <a href="https://github.com/rattlery/rtly/actions/workflows/codeql.yml"><img alt="CodeQL" src="https://img.shields.io/github/actions/workflow/status/rattlery/rtly/codeql.yml?branch=main&style=flat&label=CodeQL"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/rattlery/rtly"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/rattlery/rtly/badge"></a>
  <a href=".github/release-process.md#slsa"><img alt="SLSA Build L3" src="https://img.shields.io/badge/SLSA-Build%20L3-2f6f4e?style=flat"></a>
  <a href=".github/release-process.md#what-a-release-carries"><img alt="SBOM SPDX" src="https://img.shields.io/badge/SBOM-SPDX-2f6f4e?style=flat"></a>
  <a href=".github/release-process.md#verifying-a-release"><img alt="Signed releases" src="https://img.shields.io/badge/releases-Sigstore%20signed-2f6f4e?style=flat"></a>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset=".github/hero-dark.svg"><img src=".github/hero-light.svg" width="520" alt="A tour of rtly in five steps. Find: search for hex and read a proved contract of one of its functions. Add: one command adds it to your build. Update: later, rtly takes a new version of uuid and warns that it may weaken a contract, and rtly diff shows the old and the new one. Publish: run rtly init --ci, commit, tag and push, then CI publishes, shown by Rattlery’s own run for hex 0.3.4. Re-check: Rattlery’s builder proves it again and the package page says Re-checked: all claims."></picture>
  <br><sub>Real output, with waiting time and some lines cut, and long lines wrapped. git's own output is left out. The CI run and the package page are redrawn.</sub>
</p>

## Install

On Linux or macOS:

```sh
curl -fsSL https://rattlery.dev/install.sh | sh
```

Or with Homebrew:

```sh
brew install rattlery/tap/rtly
```

On Windows:

```powershell
winget install Rattlery.rtly
```

Or in PowerShell, which always gets the newest release, while winget can lag behind (`rtly self update` gets the newest):

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

Open a new terminal. Then ask what a function is proved to do. This needs no project and no compiler:

```sh
rtly docs github.com/rattlery/ascii is_digit
```

Adding and searching work on Linux, macOS and Windows. Building, proving and `rtly publish` need x86-64 Linux with AVX2. On a Mac or Windows, [let CI build it](https://rattlery.dev/guides/ci).

[Getting started](https://rattlery.dev/getting-started)

## Why Rattlery

- **Proofs are run again.** Rattlery's own builder [repeats them](https://rattlery.dev/recheck) after a version is published.
- **Hear about changed contracts.** `rtly update` [warns](https://rattlery.dev/guides/update) when a contract, what a function promises, changes or loses its proof.
- **Get the files that were published.** rtly checks each download against your lock file and a [signed public log](https://rattlery.dev/security).
- **Your coding agent can use it.** `rtly mcp install` sets it up and [asks about each agent](https://rattlery.dev/agents).

[More about why Rattlery](https://rattlery.dev/why)

## In your editor

`rtly lsp` gives an editor hover, completion, go to definition, rename, package help in `rtly.toml` and warnings on weak contracts. VS Code has the [Rattlery extension](https://marketplace.visualstudio.com/items?itemName=rattlery.rattlery). For other editors, `rtly editor setup <editor>` sets it up. Run `rtly editor trust` in a project of yours to let proofs and tests run there. Proofs, goals and tests need x86-64 Linux: on Windows or a Mac, use WSL or Remote SSH. [Editors](docs/usage.md#editors)

## Publish yours

Your package gets a page with its API and proofs. You need a GitHub or gitlab.com repository with a `LICENSE` file. Run `rtly init --ci`, commit, push, then push a version tag. CI proves and publishes, with no token to store. A published version cannot be changed or removed. [How to publish](https://rattlery.dev/guides/publish) · [Claim a package we imported](https://rattlery.dev/claim)

## More

[Packages](https://rattlery.dev/search) · [Commands](https://rattlery.dev/commands) · [Usage](docs/usage.md) · [Publishing](docs/publishing.md) · [Test environments](docs/environments.md) · [Check a release](.github/release-process.md#verifying-a-release) · [Security policy](.github/SECURITY.md)

Rattlery is independent and not affiliated with Anthropic. Licensed under [Apache-2.0](LICENSE).
