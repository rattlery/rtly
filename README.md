# rtly

rtly is the client for [Rattlery](https://rattlery.com), a package and proof hub for the Rattle language. Rattlery is independent and is not run by Anthropic.

## Install

Linux and macOS (Apple silicon):

```sh
curl -fsSL https://rattlery.com/install.sh | sh
```

Windows (x86-64), in PowerShell:

```powershell
irm https://rattlery.com/install.ps1 | iex
```

Both put rtly in your user folder and tell you if it is not on your PATH. More options are on the [install page](https://rattlery.com/install).

To check a download, get `checksums.txt` from the release and run `gh attestation verify checksums.txt --repo rattlery/rtly`, then `sha256sum -c --ignore-missing checksums.txt`.

## Use a package

```sh
rtly add rattlery/semver
rtly verify
```

`add` records the package in `rtly.lock` and unpacks it into `.rtly/pkgs`. After a clone, `rtly fetch` installs everything in `rtly.lock`. `verify` prints nothing when every package matches the lock file and the hub.

## Publish a package

Publishing needs:

- x86-64 Linux
- the Rattle toolchain, `antt`
- a `rattlery.json` at the project root
- a GitHub login (rtly asks for it when you publish)

```sh
rtly publish
```

From a laptop, follow [publishing from a laptop](https://rattlery.com/publish-laptop). In CI, use the [rattlery/action](https://github.com/rattlery/action) GitHub Action, described in [publishing from GitHub Actions](https://rattlery.com/publish-actions).

## Platforms

`add`, `fetch` and `verify` run on Linux, macOS (Apple silicon) and Windows (x86-64). `publish` runs on x86-64 Linux only.

## Commands

| Command | What it does |
| --- | --- |
| `rtly add <owner/name[@version]>` | add a package to rtly.lock and install it |
| `rtly fetch` | install every package listed in rtly.lock |
| `rtly verify` | check installed packages against rtly.lock and the hub |
| `rtly login` | check that your GitHub login works with the hub |
| `rtly yank <owner/name@version>` | mark a version as not installable by default |
| `rtly unyank <owner/name@version>` | undo a yank |
| `rtly doctor` | check this machine and the hub |
| `rtly init --version V --description T --license L --toolchain H [--name owner/name] [dir]` | write rattlery.json for the project in dir (default: here) |
| `rtly publish [--yes] [dir]` | sign and publish the project in dir (default: here) |
| `rtly mcp` | serve rtly to an AI assistant over MCP (stdio) |
| `rtly version` | print the rtly version |
| `rtly help [command]` | print this help, or the help of one command |

The hub is <https://api.rattlery.dev> unless `RTLY_HUB` is set.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | done |
| 1 | refused, busy (try again later), or the package or version does not exist |
| 2 | bad usage |
| 3 | verification failed |
| 4 | the hub could not be reached, or it had a problem |
| 5 | publishing is not possible on this system (x86-64 Linux only) |

## Licence

Apache-2.0. Report security problems as described in [SECURITY.md](.github/SECURITY.md).
