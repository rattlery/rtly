# rtly plugin: skill and hosted search

Find, add, verify and publish [Rattle](https://rattlery.dev) packages by asking your coding agent. rtly is the package manager for Rattle, like pip, uv or cargo, and Rattlery is its registry.

**Changing a project or publishing needs rtly installed and on PATH.** rtly is a program you [install yourself](https://github.com/rattlery/rtly#install): the plugin does not install it. Restart your agent afterwards.

## What is in the plugin

- A skill that teaches the rtly commands and what the proof labels mean. The agent runs the installed rtly in your shell.
- Rattlery's hosted MCP server at `https://api.rattlery.dev/mcp`. It needs no login, only reads, and searches packages and shows their details, READMEs and contracts.

If your app has not connected that server, open the plugin's page and add or connect it under Connectors.

## What is left out

The plugin starts no local server, runs no program of its own and has no hooks. Adding, updating, verifying and publishing are rtly commands. Where your agent cannot run commands, it can only search and read.

## Example prompts

- "Find a Rattle package that parses JSON and add it to this project."
- "What do the contracts of github.com/rattlery/hex promise?"
- "Get this package ready to publish and show me the dry run."

## What the commands change and run

- Adding, updating and removing packages writes rtly.toml, rtly.lock, .rtly/ and your Bazel files. `rtly vendor` writes vendor/rtly.
- Starting a project or a package writes new files, among them rattlery.json, AGENTS.md and, if asked, CI publish and test workflows.
- Building, proving, `rtly run` and `rtly install` compile and run code, including downloaded packages.
- `rtly test` and `rtly recheck` run a package's setup commands and tests with Docker or Podman when it names a test environment, without asking. That pulls the image it names, and setup can reach the internet, this machine's services and your local network. `--no-env` skips it.
- rtly downloads the Rattle compiler, about 300 MB unpacked, the first time it needs it. At a terminal rtly asks first. Run by an agent or a script, it downloads nothing until you allow it, and the skill tells the agent to ask you. With `--local-compiler` it uses [one you built](https://rattlery.dev/toolchain) and downloads none.
- Outside the project, rtly keeps the toolchain in ~/.rattle, downloads and builds in your cache folder (the Bazel build cache is kept at about 20 GB), and installed programs in ~/.local/bin.
- `rtly login --remember` saves a login in your system keychain, or in your user config folder without one, until `rtly logout`. An owner key from `rtly key` is kept in that folder too. Removing the plugin or rtly leaves both.

A package is published from GitHub Actions or GitLab CI (gitlab.com) with no login or key, or from your own machine with a GitHub login. Yanking, deprecating, linking and key changes need that login too. You run it yourself and confirm it in your browser. `rtly logout` ends it.

Building, proving and publishing from your own machine need x86-64 Linux with AVX2. On other systems CI publishes. Searching and installing need no login.

## What it reaches

The hosted server is at api.rattlery.dev and receives what your agent asks it, such as search words and package names.

rtly fetches packages and their details from Rattlery (api.rattlery.dev, files.rattlery.com, with a second copy of the files on Infomaniak storage, s3.gva2.infomaniak.cloud) and fetches tools from GitHub (github.com, release-assets.githubusercontent.com). Bazel builds also reach Rattlery's Bazel registry (rattlery.dev), the Bazel Central Registry (bcr.bazel.build), GitHub and, if Bazelisk downloads Bazel, releases.bazel.build. Moving a project from a maraca.toml file sends its dependency names to maraca.dev, to ask where they are. Your own dependencies may name other hosts. When you publish, your package and its proof claims go to Rattlery, where they are public for good.

Each request rtly makes to Rattlery carries the rtly version, your system and its version, the CPU architecture, the command and the CI service, if any. Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send the version only. See the [privacy policy](https://rattlery.dev/privacy).

## When something fails

- rtly is not found: install it or add it to PATH, then restart your agent.
- Publishing or fetching fails: run `rtly doctor`.
- Verification fails (exit code 3): stop and report it. Do not work around it.

## Support

[rattlery.dev/support](https://rattlery.dev/support) or <info@rattlery.dev>. Security reports: <security@rattlery.dev>.

Apache-2.0. Rattlery is an independent project, not run by Anthropic.
