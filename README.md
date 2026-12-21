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

rtly is the package manager for [Rattle](https://github.com/anthropics/rattle), like pip, uv or cargo. It downloads, installs, updates and manages packages and their dependencies from [Rattlery](https://rattlery.dev), records them in `rtly.lock` and checks every download against the hub's signed log. It works offline from its cache or `vendor/`, pins the Rattle toolchain, and writes the `bazel_dep` and registry lines so your Bazel builds just work. It also signs and publishes your own package: you build and sign on your own machine or in CI, and the hub countersigns, logs and serves it. Rattlery is an independent hub, separate from Anthropic.

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

Or with Homebrew on macOS (Apple silicon) and Linux. Intel Macs are not supported.

```sh
brew install rattlery/tap/rtly
```

Every release archive carries signed build provenance. Check one with `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Use

```sh
rtly init                    # start from an existing project
rtly search semver           # find packages (--json for scripts)
rtly info rattlery/semver    # tier and publisher (--json for scripts)
rtly add rattlery/semver     # add, lock and install
rtly remove rattlery/semver  # drop it again
rtly fetch                   # install everything in rtly.lock
rtly update                  # move to the newest versions
rtly outdated --json         # list newer versions
rtly tree --json             # show the dependency tree
rtly why rattlery/semver     # show why a package is there (--json too)
rtly vendor                  # copy archives into vendor/rtly
rtly verify                  # check installed packages against the log
rtly toolchain install       # fetch the Rattle toolchain package
rtly new acme/widgets        # create a working project folder
rtly pack --out bundle ...   # write archive and claims without a build (--prebuilt skips the source check)
rtly publish                 # sign and publish your package
rtly self update             # replace rtly with the newest signed release
rtly whoami                  # show the login saved on this device
rtly completion bash         # tab completion of commands, flags and installed packages
```

Starting from an existing project, `rtly init` writes `rattlery.json` from your `MODULE.bazel`, `LICENSE` and git remote, and shows the proof claims it found. `rtly init --ci` also writes the GitHub Actions or GitLab CI publish file, so `rtly publish` works without edits.

`rattlery.json` holds these fields. `rtly init` fills them in for you:

| Field | Holds |
| --- | --- |
| `format` | the number 1 |
| `name` | owner/name in lowercase letters, digits and single dashes |
| `version` | x.y.z, such as 1.2.0 |
| `description` | 1 to 200 plain characters, no quotes or backslashes |
| `keywords` | optional: up to 5 words of lower-case letters, digits, - and _, such as ["json"] |
| `license` | an SPDX id such as Apache-2.0, or up to 4 ids joined by OR (or by AND) |
| `toolchain` | a hash written sha256: followed by 64 hex digits |
| `cache_key` | a hash written sha256: followed by 64 hex digits, worked out from the other fields |
| `deps` | a list of {name, version, manifest} entries, [] for none |
| `files` | a list of {role, hash, size} entries with one source entry |

`rtly new acme/widgets` creates a `widgets` folder with `MODULE.bazel`, a library, a test and `rattlery.json`. `rtly self update` downloads the newest release and checks it against the release checksums before it replaces the program, and refuses when a package manager owns the install path. Downloads show progress on stderr when it is a terminal and stay silent otherwise. `outdated`, `tree`, `why` and `diff` take `--json`.

`rtly login --remember` keeps you logged in on this device, in the system keychain, until you run `rtly logout`.

`rtly add` records what you asked for in `rtly.toml`. `rtly outdated` lists newer versions, `rtly tree` and `rtly why acme/lib` show where each package comes from, and `rtly update --dry-run` shows what an update would do. `rtly update` moves your packages to their newest version. `rtly diff acme/lib 1.1.0 1.2.0` shows what changed in their contracts and proofs: a property that was proved and is not any more, more holes or axioms, or a contract that was reworded. `update` warns when a new version weakens a contract.

`rtly audit` checks rtly.lock against yanks, deprecated packages and the hub's advisory feed, lists every problem and exits 1 when it finds one. `add` and `update` print the same warnings for the version they install. Publishers can give a yank a reason with `rtly yank acme/lib@1.2.0 --reason "leaks the token"` and retire a package with `rtly deprecate acme/lib "moved" --successor acme/new`.

New versions wait 72 hours before `add` and `update` take them, so a bad release can be caught first. The publish time comes from the hub's signed log. Change it with `cooldown_hours = 24` in `rtly.toml` or `--cooldown 24`. `rtly add acme/lib@1.2.0` always installs exactly that version.

Archives are kept once per machine in your user cache folder (`RTLY_CACHE` moves it), keyed by sha256 and re-checked on every read. `rtly vendor` copies the archives in `rtly.lock` into `vendor/rtly` to commit. `rtly fetch --offline` installs only from the cache and `vendor/rtly`, and only rows the saved checkpoint covers. Run `rtly verify` once the hub is reachable.

`add`, `fetch` and `verify` run on Linux, macOS (Apple silicon) and Windows. `publish` runs on x86-64 Linux only, where `rtly toolchain install` fetches the Rattle toolchain and its Bazel workspace after checking them against the signed log, and prints the `local_path_override` line for it. The toolchain is the package `rattlery/rattle-toolchain`, checked like any other. `rtly toolchain pin 0.1.0` writes `toolchain = "0.1.0"` to `rtly.toml`, and `install` then takes only that version.

### Require witnesses

Witnesses are independent parties that cosign the hub's log, so the hub cannot show different histories to different people. None are trusted by default. To require them, pass their keys with `--witness-key <key>` (repeatable) or put them in `rtly.toml` next to `rtly.lock`:

```toml
witness_keys = ["example.com/witness+0a1b2c3d+BASE64KEY"]
witness_quorum = 1
```

`add`, `fetch` and `verify` then refuse a checkpoint without that many valid cosignatures. The quorum defaults to all listed keys. A key written `<ed25519 key>|<ML-DSA-44 key>` is a post-quantum witness and needs both of its signatures. `RTLY_WITNESS_KEYS` and `RTLY_WITNESS_QUORUM` do the same from the environment.

### Publish from GitLab CI

Link your namespace to your scope once, from your laptop: `rtly link gitlab acme`. Then give the job an identity token and run `rtly publish --yes`:

```yaml
id_tokens:
  RATTLERY_ID_TOKEN:
    aud: api.rattlery.dev
```

The job proves itself with that token, so there is no secret to store. `rtly unlink gitlab acme` removes the link.

Want a second lock on a package? `rtly key new` makes a key, `rtly key add <owner>` registers it and `rtly key require <owner/name>` makes the hub accept only releases signed with it. `rtly publish` signs with your key automatically, and `rtly verify` checks it. `rtly key remove <owner> <key-id>` revokes a key, and rtly then refuses any version it signed after that point.

[Docs](https://rattlery.dev/install) · [Why Rattlery](https://rattlery.dev/why) · [Security policy](.github/SECURITY.md)

Help: `rtly help`, `rtly --help`, `rtly help <command>` and `rtly <command> --help`. Version: `rtly --version`. Every command honours `RTLY_HUB` for another hub address.

Exit codes:

```text
Exit codes:
  0  done
  1  the hub refused, or what you asked for does not exist or could not be written
  2  bad usage, an invalid RTLY_HUB, or no rtly.lock for verify
  3  a download, package or log proof failed verification
  4  the hub could not be reached, was busy or had a problem
  5  this machine cannot publish: not x86-64 Linux, or antt or bazel is not on PATH
  6  a package in rtly.lock is not installed: run rtly fetch
```

Licensed under Apache-2.0.
