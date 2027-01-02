# Publish a package

Starting from an existing project, `rtly init` writes `rattlery.json` from your `MODULE.bazel`, `LICENSE` and git remote, and shows the proof claims it found. `rtly init --ci` also writes the GitHub Actions or GitLab CI publish file, so `rtly publish` works without edits. It uses the version of the rtly that wrote it. Commit both files, then tag that commit as it says, such as `v0.1.0`, and push the tag. Running it again updates a file rtly wrote and nobody edited, and otherwise changes nothing. A pinned version that you or a bot changed counts as an edit: `rtly init --ci --update-ci` replaces it. An older rtly leaves the file of a newer one alone, unless you pass `--update-ci`, which warns. A package in a folder of its own with no licence file takes the one at the top of the repository, if that is the licence `rattlery.json` names.

A new publish workflow comes with a test run: `.github/workflows/rtly-test.yml`, or an `rtly-test` job in a new `.gitlab-ci.yml`. `rtly init --ci --test` adds it to a project that already publishes from CI, leaves the publish workflow as it is, and prints the job for a GitLab file that is already there. Where another GitHub workflow already publishes the package, rtly writes no second one. A run that writes no new publish workflow names that command instead of adding the test run. It runs `rtly test` on pull requests and the default branch, with no secret. A failed test turns your CI red but never stops publishing. rtly never changes it afterwards, and once deleted it stays gone. Proofs need about 16 GB of memory, which GitHub's standard runner has in public repositories but not in private ones (8 GB), and gitlab.com's default runner does not have, so pick a larger runner there.

For a new release, `rtly bump patch` (or `minor`, `major`, or a version such as `2.0.0-rc.1`) raises the version in `rattlery.json` and `MODULE.bazel` and prints the tag command. When it cannot tell which version `MODULE.bazel` states, it says so and changes neither file.

`rtly publish` claims every `rattle_library` the package ships. Those under `examples/` or `tests/` count only when there is no other, a folder with its own `MODULE.bazel` never counts, and hidden folders are not shipped. Bazel runs without your bazelrc files, as on the hub. Only the registry and Rust channel lines of `.bazelrc` are kept. A failed proof or build stops the publish. When every proof passed and only tests did not, rtly names them in a warning and publishes: they may need something the build does not have, such as a database. `rtly test` still fails on them. Several libraries need `MODULE.bazel` in the package folder, beside `rattlery.json`.

`MODULE.bazel` needs `bazel_dep(name = "rattle")`. It needs no `local_path_override`: without one, rtly hands Bazel the built one in `$RATTLE_HOME/rattle`, or else its installed toolchain, and fetches one when there is neither and [that is allowed](usage.md). An override you wrote is used as it is.

A package may be partly proved. Libraries with `proved = False` are listed as not proved, their claims are only assumed, and `rtly publish` says which parts are proved before the upload. When every library sets `proved = False`, or a proved one depends on such a library, the package gets no proofs listed. rtly says why, and still publishes it if Bazel builds it.

A library can depend on other packages from the hub. A package that a `local_path_override` takes from a folder becomes a dependency when users get it under the name your BUILD files use, and it is published in the same run or already. A version still waiting for its witness, or yanked, is stated and named in a warning. A folder with an incomplete `rattlery.json` is left out with a warning, or goes up at the version yours already states. A dependency that cannot be looked up or checked stops the publish: run it again once that is solved. When rtly warns that a package is not published, publish it first and add it too. Run `rtly add`, use the label it prints and publish: the dependencies come from `rtly.lock`, and the proofs that use them are still claimed. A version listed in `rattlery.json` is the oldest a user may get, not an exact one, and `rtly add`, `update` and `remove` keep the list in step with `rtly.lock`. A library that depends on code from outside the hub is published without claims for it.

## Preview

A repository with several packages publishes them together with `rtly publish --all`. It takes every folder that has `MODULE.bazel` and `rattlery.json`, puts each after those it needs, skips versions already published and asks once. When one fails, those that need it are skipped, the others go on and it exits with an error. A version already published with other files fails, but what needs it still goes out. A failed log check (exit 3) or Ctrl-C stops the run. Two folders with one package name stop it before anything is sent. It uploads exactly the files it listed, and refuses a package whose files changed since. `rtly publish --all --dry-run` shows the order.

`rtly publish --dry-run` works on any system, with no login and no toolchain. It lists the files and their size, the name, version, description, claim count where it shows before the build, warnings and problems. It sends nothing, and exits 1 when there is a problem.

A publish and its dry run compare the claims with the newest earlier version, as `rtly diff` does. If a patch release drops or changes one, you get a warning that names what changed and a version number that would fit. It never stops a publish.

A publish and its dry run warn about a proved function whose `ensures` says nothing. Either one is always true, or none mentions the result or a changed argument. The second is fine for a clause that only says for which inputs the function returns. The warning never stops the publish. The dry run can tell only for a Bazel project.

## After the upload

`rtly publish` checks the hub's answer as `rtly verify` does: the signed public log must hold exactly your upload. When the log does not show it yet, it says so and you check later with `rtly verify`. When something does not fit, it exits 3, keeps the answer in a `rtly-receipt-*.json` file for <security@rattlery.dev>, and the version may be live all the same. `--json` reports this as `log_check`: `verified`, `not_yet` or `failed`.

## What is refused

`rtly init` and `rtly publish` check before anything is built, and list every problem at once.

| Problem | Fix |
| --- | --- |
| no `rattlery.json` | run `rtly init` |
| no toolchain and no `local_path_override` for rattle | `publish` fetches it where allowed, else run `rtly toolchain install` |
| not x86-64 Linux | publish from CI, which `rtly init --ci` sets up |
| a `logic` other than `@rattle//compiler:front_logic` | use that one, or remove it |
| any other `rattle_library` setting that could change what is proved | remove it if the library still proves without it, or [open an issue](https://github.com/rattlery/rtly/issues) |

These count per library. Libraries with no such problem are still claimed, and rtly says which ones it leaves out and why. A package whose libraries declare `axioms` or repeat a name, and so cannot be checked, is published with no proofs listed.

Proofs that share a name are accepted with a warning. Give each its own name, so readers and reports can tell them apart.

`rattlery.json` may have any layout. rtly makes the exact bytes the hub checks. rtly 0.15 and older need it on one line, which is how rtly writes it. `rattlery.json` holds these fields. `rtly init` fills them in for you:

| Field | Holds |
| --- | --- |
| `format` | the number 1 |
| `name` | the full source address, such as github.com/acme/widgets, in lower case |
| `version` | x.y.z, such as 1.2.0 |
| `description` | 1 to 200 plain characters, no quotes or backslashes. A longer one is cut to fit |
| `keywords` | optional: up to 5 words of lower-case letters, digits, - and _, such as ["json"] |
| `license` | an SPDX id such as Apache-2.0, or up to 4 ids joined by OR (or by AND) |
| `toolchain` | a hash written sha256: followed by 64 hex digits |
| `cache_key` | a hash written sha256: followed by 64 hex digits, worked out from the other fields |
| `deps` | a list of {name, version, manifest} entries, [] for none: rtly takes them from rtly.lock, and each version is the oldest a user may get |
| `files` | a list of {role, hash, size} entries with one source entry |

`rtly new github.com/acme/widgets` creates a `widgets` folder with `MODULE.bazel`, a library, a test and `rattlery.json`. After a clone, run `rtly fetch` before Bazel. `rtly self update` downloads the newest release, checks the signature on its checksums and the archive against them before it replaces the program. It refuses when Homebrew installed it or the folder cannot be written. For a copy from Scoop or Chocolatey it also names their own update command. Downloads show progress on stderr when it is a terminal and stay silent otherwise. `outdated`, `tree`, `why` and `diff` take `--json`.

The hub takes 30 publishes and changes an hour from an account. Every GitHub Actions job waits for the limit to lift, up to 65 minutes for each change, so give a job that publishes many packages a `timeout-minutes` that allows for it. The wait uses the job's minutes, and `RTLY_WAIT_FOR_LIMIT=0` turns it off. Elsewhere, GitLab CI included, rtly stops and says when to run it again. `rtly publish --all` ends at the limit, and running it again carries on where it stopped.

## Publish from GitLab CI

In a gitlab.com repository `rtly init` writes the name `gitlab.com/group/project`, with any subgroups. A job publishes it with no link and no GitHub account. `rtly yank` and `rtly deprecate` for it run in a job of the same project, not on a laptop.

To publish a `github.com` name from GitLab CI instead, link your namespace to your scope once, from your laptop: `rtly link gitlab acme`, adding the scope last when it is an organisation you run, as in `rtly link gitlab acme/libs acme`. `rtly unlink gitlab acme` removes the link.

Run `rtly init --ci`, commit, and push a tag. It writes this to `.gitlab-ci.yml`, or prints it when you already have the file:

```yaml
include:
  - remote: https://rattlery.dev/ci/gitlab/publish-vX.Y.Z.yml
    integrity: sha256-...
```

The address holds the publish job for that rtly release and never changes. The job proves itself with a GitLab identity token, so there is no secret to store. This works on gitlab.com only: from a self-hosted GitLab, publish from your own machine.

Want a second lock on a package? `rtly key new` makes a key, `rtly key add <owner>` registers it, with an owner such as `github.com/acme`, and from then on the hub accepts only releases signed with it. It asks first (`--yes` for scripts), since publishing from CI without the key stops. The key helps only when it stays off GitHub. For everyone else, publishing from CI with the GitHub login is the recommended way. `rtly key off <owner>` ends the requirement and removes every registered key, so add them again to turn it back on. While it is on, adding, removing and switching off need a signature by a registered key, and the first key of an owner asks you to sign in to GitHub again. Keep a second key somewhere safe: point `RTLY_KEY` at another file, run `rtly key new`, then `rtly key add <owner> --sign-with <first key file>`. Lost the key? Write to <security@rattlery.dev>. `rtly publish` signs with your key file, which counts once the key is added with `rtly key add`, and `rtly verify` checks it. rtly also reads the owner's list of key changes, which the log proves, saves it, and warns when a version does not fit. `rtly key remove <owner> <key-id>` revokes a key, and rtly then refuses any version it signed after that point. Removing the last key also switches the requirement off.

To publish a key-protected package from CI without the key on CI, sign on your own machine and commit the result. Run `rtly pack --out bundle ...` and `rtly sign bundle/archive.tar.gz -o bundle/owner.sig`, commit the `bundle` folder (`rtly pack --out bundle` leaves the archive, the claims and the signature there out of the archive, so packing the tag gives the same bytes), and let the job run `rtly publish --archive bundle/archive.tar.gz --signature bundle/owner.sig`. Both commands read the name and version from the archive's `rattlery.json` and print them. The job uploads the archive as it is and never signs. A plain `rtly publish` of that repository would ship the `bundle` folder inside the package, and warns about it. The signature binds the name, the version and the archive's uncompressed tar, so it fits that archive only: sign again for every release. The signature also covers the exact bytes of `claims.json` (next to the archive, or `--claims`), so the job cannot swap the claims. `rtly publish --archive` checks the signature locally first when it knows your public key (`--public-key <file>`, or your own key file). Add `--folder <dir>`, the directory the archive was packed from, so the package page can link to it. `rtly sign` refuses to overwrite a file.
