# Publish a package

Starting from an existing project, `rtly init` writes `rattlery.json` from your `MODULE.bazel`, `LICENSE` and git remote, and shows the proof claims it found. `rtly init --ci` also writes the GitHub Actions or GitLab CI publish file, so `rtly publish` works without edits.

`rtly publish` claims every `rattle_library` the package ships. Those under `examples/` or `tests/` count only when there is no other, a folder with its own `MODULE.bazel` never counts, and hidden folders are not shipped. Bazel runs without your bazelrc files, as on the hub, keeping only the registry lines of `.bazelrc`. Several libraries need `MODULE.bazel` in the package folder, beside `rattlery.json`.

`MODULE.bazel` needs `bazel_dep(name = "rattle")`. It needs no `local_path_override`: without one, rtly hands Bazel the toolchain from `rtly toolchain install`, or else the one in `$RATTLE_HOME/rattle`. An override you wrote is used as it is.

A package may be partly proved. Libraries with `proved = False` are listed as not proved, their claims are only assumed, and `rtly publish` says which parts are proved before the upload.

## What is refused

`rtly init` and `rtly publish` check before anything is built, and list every problem at once.

| Problem | Fix |
| --- | --- |
| no `rattlery.json` | run `rtly init` |
| no toolchain and no `local_path_override` for rattle | run `rtly toolchain install` |
| not x86-64 Linux | publish from CI, which `rtly init --ci` sets up |
| every library sets `proved = False`, or a proved one depends on such a library | prove at least one, and no proved library may depend on an unproved one |
| a `logic` other than `@rattle//compiler:front_logic` | use that one, or remove it |
| any other `rattle_library` setting that could change what is proved | remove it if the library still proves without it, or [open an issue](https://github.com/rattlery/rtly/issues) |

Proofs that share a name are accepted with a warning. Give each its own name, so readers and reports can tell them apart.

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

`rtly new acme/widgets` creates a `widgets` folder with `MODULE.bazel`, a library, a test and `rattlery.json`. `rtly self update` downloads the newest release, checks the signature on its checksums and the archive against them before it replaces the program, and refuses when a package manager owns the install path. Downloads show progress on stderr when it is a terminal and stay silent otherwise. `outdated`, `tree`, `why` and `diff` take `--json`.

## Publish from GitLab CI

Link your namespace to your scope once, from your laptop: `rtly link gitlab acme`, adding the scope last when it is an organisation you run, as in `rtly link gitlab acme/libs acme`. Then give the job an identity token and run `rtly publish --yes`:

```yaml
id_tokens:
  RATTLERY_ID_TOKEN:
    aud: api.rattlery.dev
```

The job proves itself with that token, so there is no secret to store. `rtly unlink gitlab acme` removes the link.

Want a second lock on a package? `rtly key new` makes a key, `rtly key add <owner>` registers it and `rtly key require <owner/name>` makes the hub accept only releases signed with it. `rtly publish` signs with your key automatically, and `rtly verify` checks it. `rtly key remove <owner> <key-id>` revokes a key, and rtly then refuses any version it signed after that point.

To publish a key-protected package from CI without the key on CI, sign on your own machine and commit the result. Run `rtly pack --out bundle ...` and `rtly sign bundle/archive.tar.gz -o bundle/owner.sig`, commit the `bundle` folder, and let the job run `rtly publish --archive bundle/archive.tar.gz --signature bundle/owner.sig`. Both commands read the name and version from the archive's `rattlery.json` and print them. The job uploads the archive as it is and never signs. The signature binds the name, the version and the archive's uncompressed tar, so it fits that archive only: sign again for every release. The signature also covers the exact bytes of `claims.json` (next to the archive, or `--claims`), so the job cannot swap the claims. `rtly publish --archive` checks the signature locally first when it knows your public key (`--public-key <file>`, or your own key file). `rtly sign` refuses to overwrite a file.
