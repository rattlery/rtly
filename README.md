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
  <a href="https://rattlery.dev"><img alt="rattlery.dev" src="https://img.shields.io/badge/rattlery.dev-open-15231D?style=flat"></a>
</p>

rtly installs [Rattle](https://github.com/anthropics/rattle) packages from [Rattlery](https://rattlery.dev) and checks every one against the hub's signed log. It also signs and publishes your own package: you build and sign on your own machine or in CI, and the hub countersigns, logs and serves it. Rattlery is an independent hub, separate from Anthropic.

## Install

```sh
curl -fsSL https://rattlery.dev/install.sh | sh
```

```powershell
irm https://rattlery.dev/install.ps1 | iex
```

Every release archive carries signed build provenance. Check one with `gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly`.

## Use

```sh
rtly search semver
rtly add rattlery/semver
rtly verify
rtly publish
```

Starting from an existing project, `rtly init` writes `rattlery.json` from your `MODULE.bazel`, `LICENSE` and git remote, and shows the proof claims it found. `rtly init --ci` also writes the GitHub Actions or GitLab CI publish file, so `rtly publish` works without edits.

`rtly login --remember` keeps you logged in on this device, in the system keychain, until you run `rtly logout`.

`rtly update` moves your packages to their newest version. `rtly diff acme/lib 1.1.0 1.2.0` shows what changed in their contracts and proofs: a property that was proved and is not any more, more holes or axioms, or a contract that was reworded. `update` warns when a new version weakens a contract.

New versions wait 72 hours before `add` and `update` take them, so a bad release can be caught first. The publish time comes from the hub's signed log. Change it with `cooldown_hours = 24` in `rtly.toml` or `--cooldown 24`. `rtly add acme/lib@1.2.0` always installs exactly that version.

`add`, `fetch` and `verify` run on Linux, macOS (Apple silicon) and Windows. `publish` runs on x86-64 Linux only, where `rtly toolchain install` fetches the signed Rattle toolchain after checking its hash and GitHub build provenance.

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

Want a second lock on a package? `rtly key new` makes a key, `rtly key add <owner>` registers it and `rtly key require <owner/name>` makes the hub accept only releases signed with it. `rtly publish` signs with your key automatically, and `rtly verify` checks it.

[Docs](https://rattlery.dev/install) · [Why Rattlery](https://rattlery.dev/why) · [Security policy](.github/SECURITY.md)

Run `rtly help <command>` for one command. Exit codes:

```text
Exit codes:
  0  done
  1  the hub refused or was busy, the package or version does not exist, that version is already unpacked, or every version is still inside the cooldown (add)
  1  the hub refused or was busy, or the package or version does not exist (diff)
  1  the hub refused or was busy, the package or version does not exist, or rtly.lock could not be read (fetch, verify, update)
  1  the hub refused or was busy, the login was denied, or rattlery.json is missing, too big, unsafe or rejected (publish)
  1  the hub refused or was busy, the login was denied, or the package or version does not exist (login, logout, link, unlink, yank, unyank, key)
  1  the hub refused or was busy (search)
  1  rattlery.json could not be written or already exists (init)
  1  the claims could not be gathered, or the build did not prove the package (claims)
  1  the report could not be written (doctor)
  1  the release does not exist, or the toolchain folder could not be written (toolchain)
  2  bad usage: wrong arguments, an unknown command or package spec, or RTLY_HUB is not a valid hub address (search, add, update, diff, fetch, login, logout, link, unlink, yank, unyank, key, help, init, claims, toolchain)
  2  bad usage, an invalid RTLY_HUB, or no rtly.lock in this folder (verify)
  2  bad usage, an invalid RTLY_HUB, or publishing was not confirmed (publish)
  3  a download or its log proof failed verification (add, update, fetch)
  3  a package failed verification, or a locked package is not installed (verify)
  3  the bundle failed its hash or build provenance check (toolchain)
  4  the hub could not be reached, was not a hub, or had a problem (search, add, update, diff, fetch, verify, publish, login, logout, link, unlink, yank, unyank, key)
  4  the hub could not be reached, or it had a problem (doctor, mcp)
  4  the release could not be downloaded (toolchain)
  5  this machine is not x86-64 Linux with AVX2 (toolchain)
  5  publishing is not possible: not x86-64 Linux, or antt or bazel is not on PATH (publish, claims, doctor)
```

Licensed under Apache-2.0.
