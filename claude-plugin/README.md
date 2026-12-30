# rtly plugin for coding agents

Find, add, verify and publish [Rattle](https://rattlery.dev) packages by asking your coding agent. rtly is the package manager for Rattle, like pip, uv or cargo, and Rattlery is its registry.

**rtly must be installed and on PATH.** [Install it](https://rattlery.dev/install), then restart your agent. The plugin does not install it. Without it the `rtly` MCP server cannot start and shows no message.

## What is in the plugin

- A skill that teaches the rtly commands and what the proof labels mean.
- The `rtly mcp` server, which runs the rtly on your machine.

## Example prompts

- "Find a Rattle package that parses JSON and add it to this project."
- "What do the contracts of github.com/rattlery/hex promise?"
- "Get this package ready to publish and show me the dry run."

## What it changes and runs

- Adding, updating and removing packages writes rtly.toml, rtly.lock, .rtly/ and your Bazel files. `rtly vendor` writes vendor/rtly.
- Starting a project or a package writes new files, among them rattlery.json, AGENTS.md and, if asked, CI publish and test workflows.
- Building, proving, `rtly run` and `rtly install` compile and run code, including downloaded packages.
- Outside the project, rtly keeps the toolchain in ~/.rattle, downloads and builds in your cache folder, settings, logins and keys in your config folder or system keychain, and installed programs in ~/.local/bin.
- `rtly test` and `rtly recheck` run a package's setup commands and tests with Docker or Podman when it names a test environment, without asking. That pulls the image it names, and setup can reach the internet, this machine's services and your local network. `--no-env` skips it.
- `rtly self update` replaces rtly with a newer release.

Publishing with the MCP server is a dry run until the agent passes back the exact name and version. The agent is told to ask you first, but the server cannot check that it did.

A package is published from GitHub Actions or GitLab CI (gitlab.com) with no login or key, or from your own machine with a GitHub login. Only then do you need `rtly login`. You run it yourself. Over MCP the agent may start it, and only you can confirm it in your browser. `rtly logout` ends it.

Building, proving and publishing need x86-64 Linux. Searching and installing need no login.

## What it sends

rtly fetches packages and their details from Rattlery (api.rattlery.dev, files.rattlery.com, with a second copy of the files on Infomaniak storage, s3.gva2.infomaniak.cloud) and fetches tools from GitHub (github.com, release-assets.githubusercontent.com). Bazel builds also reach Rattlery's Bazel registry (rattlery.dev), the Bazel Central Registry (bcr.bazel.build) and, if Bazelisk downloads Bazel, releases.bazel.build. Moving a maraca.toml project with `rtly init` also asks maraca.dev. Your own dependencies may name other hosts. When you publish, your package and its proof claims go to Rattlery, where they are public.

Each request to Rattlery carries the rtly version, your system, the CPU architecture, the command and the CI service, if any. Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send the version only. See the [privacy policy](https://rattlery.dev/privacy).

## When something fails

- rtly is not found or the server does not start: run `rtly version`, then install rtly or add it to PATH and restart your agent.
- Publishing or fetching fails: run `rtly doctor`.
- Verification fails (exit code 3): stop and report it. Do not work around it.

## Install from this repository

Pick your agent.

Claude Code:

    /plugin marketplace add rattlery/rtly
    /plugin install rtly@rattlery

GitHub Copilot CLI:

    copilot plugin marketplace add rattlery/rtly
    copilot plugin install rtly@rattlery

Cursor, or any other agent:

    rtly mcp install

## Support

[rattlery.dev/support](https://rattlery.dev/support) or <info@rattlery.dev>. Security reports: <security@rattlery.dev>.

Apache-2.0. Rattlery is an independent project, not run by Anthropic.
