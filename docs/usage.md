# Use rtly

## Commands

```sh
rtly init                               # start from an existing project
rtly search semver                      # find packages (--json for scripts)
rtly search --functions sort            # find functions across packages
rtly info github.com/rattlery/semver    # licence, versions, dependencies, proofs (--json for scripts)
rtly docs github.com/rattlery/semver    # API with proof status (add an item, or --readme)
rtly info --functions github.com/rattlery/semver   # its functions, contracts and proof status
rtly add github.com/rattlery/semver     # add, lock and install
rtly add --dry-run github.com/rattlery/semver   # say what an add would do
rtly remove github.com/rattlery/semver  # drop it again
rtly install github.com/acme/widgets    # build its program into ~/.local/bin (again to update)
rtly install --list                     # programs installed that way
rtly uninstall github.com/acme/widgets  # remove them
rtly fetch                              # install everything in rtly.lock
rtly fetch --locked                     # the same for CI: fail if rtly.lock would change
rtly lock                               # make rtly.lock match rtly.toml (--check only checks)
rtly list                               # list packages with version, kind and licence
rtly update                             # move to newer versions, within the ranges
rtly audit --fix                        # move off yanked and advised versions
rtly audit --calls                      # which calls into packages rest on a proof
rtly licenses                           # licences of every package
rtly sbom > sbom.cdx.json               # CycloneDX bill of materials
rtly cache                              # size of the download cache (cache clean empties it)
rtly outdated --json                    # list newer versions
rtly tree --json                        # show the dependency tree
rtly why github.com/rattlery/semver     # show why a package is there (--json too)
rtly vendor                             # copy archives into vendor/rtly
rtly verify                             # check installed packages against the log
rtly toolchain install                  # fetch the Rattle toolchain package
rtly new myapp                          # create a project that uses packages, not for publishing
rtly new github.com/acme/widgets        # create a project folder with AGENTS.md (--license L, default Apache-2.0; --no-agents skips AGENTS.md)
rtly pack --out bundle ...              # write archive and claims without a build (--prebuilt skips the source check)
rtly publish                            # sign and publish your package
rtly publish --dry-run                  # list what would be uploaded and what is wrong, sending nothing
rtly sign bundle/archive.tar.gz -o bundle/owner.sig   # sign offline with your owner key
rtly publish --archive bundle/archive.tar.gz --signature bundle/owner.sig   # upload that archive as it is, no prompt
rtly self update                        # replace rtly with the newest signed release (--check only looks)
rtly self install                       # Windows: install this rtly for you and list it in Installed apps
rtly toolchain list                     # installed toolchains and their size
rtly toolchain remove 0.1.0             # delete one, saying so when this project uses it
rtly self uninstall                     # remove rtly, keeping settings, keys and on Linux and macOS your sign-in
rtly whoami                             # show the login saved on this device
rtly completion bash                    # tab completion of commands, flags and installed packages (PowerShell: rtly completion powershell | Out-String | Invoke-Expression)
```

`rtly login --remember` keeps you logged in on this device, in the system keychain, until you run `rtly logout`.

## Programs

`rtly install <package>` fetches and checks a package as `rtly add` does, builds its program with Bazel, and copies the program to `--to`, `RTLY_INSTALL` or `~/.local/bin`. It needs x86-64 Linux, Bazel and gcc. With several programs it lists them and takes `--bin`. One in a test, example or benchmark folder needs `--bin` when there is another. It replaces a file it did not put there only with `--force`.

## Package names

A package name is its full source address, such as `github.com/rattlery/hex`. The last part is the package and the rest is the owner. Where only one package in `rtly.lock` ends in `hex`, commands take `hex` alone.

## Ranges and the lockfile

`rtly add "github.com/acme/lib@^1.2"` keeps the range in `rtly.toml`. `^1.2`, `~1.2.3`, `>=1.0 <2` and `=1.2` work.

`rtly update` stays inside the range and says when something newer is outside it. `rtly update --latest github.com/acme/lib` takes it and rewrites the range. An exact pin stays exact at the new version.

An exact version such as `rtly add github.com/acme/lib@1.2.0` is kept as `=1.2.0`, so `update` leaves it there.

When packages ask for different versions of one package, `rtly.lock` holds the highest version asked for, as Bazel does. A higher version that is already locked stays. rtly warns and names every side when the version does not fit what one of them asked for. `rtly update` leaves a package that only other packages need at the version they ask for, and `rtly update github.com/acme/lib` moves it.

An exact pin of yours stays, with a warning. In a Bazel project rtly then writes a `single_version_override` into `MODULE.bazel`. Bazel builds the pinned version too, and rtly removes the line once nothing needs it.

`rtly lock` changes `rtly.lock` only as far as `rtly.toml` requires. `rtly fetch` warns when the two differ. In CI use `rtly fetch --locked`.

rtly before 0.13 cannot read a lock written by rtly 0.13: it says `unknown key "signed"`. Run `rtly self update` there, and do not delete the lock. Move everyone on a project, and its CI, together.

A project made by an older rtly still works. `rtly fetch --locked` passes on its lock and says that it has the old names. `rtly lock` writes the new ones. A command that rewrites `rtly.lock`, `rtly.toml` or `rattlery.json` with full names says so: commit those files.

`fetch`, `verify`, `add`, `update`, `remove`, `lock`, `vendor` and `audit --fix` also move the installed version that `rtly.lock` names to its new folder under `.rtly/pkgs/github.com`. Anything else under `.rtly/pkgs` stays where it is. A linked `.rtly/pkgs` stays a link, and rtly says that it writes where it points.

Project commands look upwards for `rtly.toml` or `rtly.lock`, as cargo does. They name the folder when it is not the current one. `add` prints the proof, trust and re-check state of each package. With several names it adds all of them or none. `.rtly` holds its own `.gitignore`, so installed packages stay out of git.

## Notices

Once a day, after a command on a terminal and outside CI, rtly says when there is a newer rtly or a locked package is newer, yanked or has an advisory. It asks the release page and the hub with plain reads. `RTLY_NO_UPDATE_NOTIFIER=1`, or `notices = false` in `rtly/config.toml` in your user config folder, turns it off. `--quiet` (`-q`) keeps only warnings and errors, and `NO_COLOR` turns colour off.

`rtly add` records what you asked for in `rtly.toml`. `rtly outdated` lists newer versions, `rtly tree` and `rtly why github.com/acme/lib` show where each package comes from, and `rtly update --dry-run` shows what an update would do. `rtly add --dry-run` does the same for an add. `rtly update` moves your packages to the newest version inside their range, and `--latest` goes past it. `rtly diff github.com/acme/lib 1.1.0 1.2.0` shows what changed in their contracts and proofs: a property that was proved and is not any more, more holes or axioms, or a contract that was reworded. `rtly diff --claims base.json head.json` compares two files written by `rtly claims --json` in the same way, without the hub. `update` warns when a new version weakens a contract.

`rtly audit` checks rtly.lock against yanks, deprecated packages and the hub's advisory feed, lists every problem and exits 1 when it finds one. `rtly audit --fix` moves to a version without the problem, and a later update of another package does not go back below it. `add` and `update` print the same warnings for the version they install. `audit` also prints a note for each locked package with a proved contract that promises nothing, without changing its exit code. Publishers can give a yank a reason with `rtly yank github.com/acme/lib@1.2.0 --reason "leaks the token"`. A yanked version still installs when you name it, with a warning. It is skipped when none is named. Retire a package with `rtly deprecate github.com/acme/lib "moved" --successor github.com/acme/new`.

`rtly audit --calls` also lists the functions of your locked packages that your own code calls. Those without a proved contract come first. Each line gives the number of calls and the first use. The contract column has four values:

- `proved`: the package claims the contract as proved.
- `not proved`: a contract is written but not claimed as proved.
- `none`: the function has no contract.
- `not known`: the claims could not be read, or a claim cannot be matched for certain. Two functions of one name in a file do that.

A claim about a whole crate, such as memory safety, does not count as a function's contract. The list comes from the sources and builds nothing. It follows `use` paths, aliases and re-exports.

A use it cannot resolve is named and counted, never guessed. A function passed as a value is one. Calls into `std`, `core` and `alloc` are skipped. Method calls such as `value.len()` are only counted, since only the compiler knows whose method it is.

Tests and generated code are left out. The exit code of `rtly audit` stays the same.

`rtly pack --out <folder> --name github.com/owner/name --version V --description T [--keywords a,b] --license L --toolchain H [--date YYYY-MM-DD] [--package folder] [--prebuilt] [dir]` writes `archive.tar.gz` and `claims.json` for the project in `dir` (the current folder by default) without building it. It claims every `rattle_library` it can read, as the hub does, and says which ones it leaves out. `--package` is still taken but no longer narrows the claims. `--date` is needed for a GPL-family licence, and `--prebuilt` skips the source check and writes empty claims.

`rtly recheck github.com/acme/lib@1.2.0` proves a published version's claims again on your machine. It fetches the version and its claims through the signed log, so a claims file that does not match the log is refused. It runs the installed Rattle toolchain on the version and prints each claimed property with the status it reproduced. The run executes the package's proofs with the installed toolchain on your machine and is not sandboxed. If Rattlery has logged its own re-check, found by reading the log itself, it then says whether yours matches, names each property that differs and shows the compiler hash of your machine and of Rattlery, and says when they differ. A version that builds with Bazel is built with `bazel`, or tested when it has tests. That build includes the Rattle standard library and usually takes about 10 minutes, about 10 GB of disk and 10 GB of memory. It exits 7 when a claimed proof could not be checked, such as after a crash or the time limit, and names it with the reason. It exits 1 when a claimed proof does not reproduce or the result differs from Rattlery's, and 3 when the log holds a re-check but the hub does not serve its verdict intact. It needs x86-64 Linux, and for a Bazel version `bazel` and `gcc` on PATH. It writes `.rtly` in the current folder, its caches in your user cache folder and what it trusts of the log in your user config folder.

`rtly add` and `rtly update` take the newest version at once. There is no waiting period. When a version they bring in was proved with another Rattle compiler than yours, they say so in one line and still take it. `add` accepts several packages. `rtly add github.com/acme/lib@1.2.0` installs exactly that version. `@0.3` is read as `^0.3` and `@latest` as no version. `remove` and `update` take several packages too.

Archives are kept once per machine in your user cache folder (`RTLY_CACHE` moves it), keyed by sha256 and re-checked on every read. `rtly vendor` copies the archives in `rtly.lock` and the signed log checkpoint into `vendor/rtly` to commit. `rtly fetch --offline` installs only from the cache and `vendor/rtly`, and only rows that the saved or vendored checkpoint covers. Run `rtly verify` once the hub is reachable.

`add`, `fetch` and `verify` run on Linux, macOS (Apple silicon) and Windows. Intel Macs are not supported. `publish` runs on x86-64 Linux only, and the toolchain needs a CPU with AVX2. On such a machine, `publish`, `claims` and `recheck` fetch a missing toolchain themselves. `rtly toolchain install` fetches the Rattle toolchain and its Bazel workspace after checking them against the signed log, and prints the `local_path_override` line for it where Bazel needs one. The line says `path = ".rtly/rattle"`. That is a link that `install` makes in the project and moves to each new toolchain. The line never changes and holds no home folder.

The link leads to a copy of the workspace in `~/.rattle/workspaces`. A build never writes into the checked toolchain. After a fresh clone, run `rtly toolchain install` to make the link. A version already installed is not downloaded again. A changed one is repaired.

On Linux and macOS, `rtly self uninstall` lists what it removes and asks first (`--yes` answers, `--all` also signs out and deletes settings and keys). The toolchain is the package `github.com/rattlery/rattle-toolchain`, checked like any other, except that `min_tier` covers dependencies only. `rtly toolchain pin 0.1.1` writes `toolchain = "0.1.1"` to `rtly.toml`, and `install` then takes only that version.

## What rtly sends

Each request to Rattlery (`api.rattlery.dev`, `files.rattlery.com` and `rattlery.dev`) carries a User-Agent like this one:

```text
rtly/0.15.0 (linux; amd64; ubuntu 24.04; ci=github; cmd=fetch)
```

It names the rtly version, the system and processor type, the CI service and the command. Rattlery counts these to see which systems to support. The line holds no user name, computer name, path, package name or lasting id. An unusual Linux is sent only as `linux`.

Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send only `rtly/0.15.0`. Any value works except empty, `0` and `false`. Every other address, such as GitHub or your own `RTLY_HUB`, always gets only the version.

The request itself still says what you ask for, such as the package to download. `rtly login` and `rtly publish` also prove who you are with GitHub.

## Use with an AI assistant

AI assistants can use rtly over MCP: run `rtly mcp` as a stdio server. In Claude Code: `claude mcp add rtly -- rtly mcp`.

Its tools are named like the commands. `search` finds packages or functions. The others are `info`, `add`, `remove`, `update`, `fetch`, `lock`, `list`, `tree`, `why`, `outdated`, `diff`, `audit`, `verify`, `doctor`, `init`, `claims`, `publish`, `contracts` and `readme`. `contracts` shows what each function promises and `readme` shows the package's README. `publish` is a dry run unless `confirm` holds the exact `name@version`, and signing in stays yours: `rtly login --remember`. `add` takes several packages in `names`. Every other tool that takes a package calls it `name`.

## Find and add a package

`rtly search <words>` lists matching packages by full name with the newest version. It shows 20, and `--limit N` shows up to N. Pass that name to `rtly add`:

`rtly search --functions <text>` searches the functions of published packages and prints each one's package, version, name, signature, contract and proof status. `--limit` and `--json` work here too.

```sh
rtly search postgresql                          # find packages by word
rtly add github.com/rattlery/json               # JSON
rtly add github.com/iluebbe/coilson             # JSON, another parser
rtly add github.com/jrusso1020/rattle-pack      # HTTP/1.1 and PostgreSQL
rtly add github.com/danieljohnmorris/rattle-tls # TLS 1.3
```

Browse all packages at [rattlery.dev](https://rattlery.dev/search).

## Proof and trust

`rtly search` and `rtly info` use the words the site uses, and name two things apart. Proof is what was claimed or proved: `Proved by publisher`, `Proved at import`, `Partial`, `No proofs listed`, `Not checked` or `Failed`. Trust is the tier that `min_tier` compares: `imported`, `signed`, `ci-built` or `re-checked`. Rattlery's own re-check is also shown next to them.

rtly warns about a disputed version and takes it. With `refuse_disputed = true` in `rtly.toml`, `add`, `update`, `fetch` and `verify` refuse it instead, except `fetch --offline`, which cannot ask the hub.

## Scripts

`add`, `remove`, `update`, `fetch`, `lock`, `list`, `licenses`, `cache`, `verify`, `audit`, `publish` and `doctor` take `--json`. They print one JSON object on stdout and everything else on stderr. `info`, `search`, `outdated`, `tree`, `sbom`, `diff`, `why`, `claims` and `toolchain install` print their own output, and the same error fields on a failure.

A failure adds `error.code`, `error.message` and `error.exit`. The codes do not change: `refused` (1), `usage` (2), `verify_failed` (3), `network` (4), `unsupported` (5), `not_installed` (6) and `cannot_run` (7). A missing package is `not_found` (1).

`audit` uses `problems_found` (1) when a locked package has a problem, and names the version that fixes it in `fixed`. With `--calls` it adds `calls`: the called functions in `packages`, and counts of what was left open.

`updated` lists every package that moved, with `from` and `to`, also when `add`, `remove` or `audit --fix` moved it. `lock` lists them in `changes`. `held_back` of `update` lists the packages that stay behind a newer version, which `latest` names. `add` and `info` give `trust_tier`, which is the word `min_tier` takes. `doctor` gives `checks`, each with a name, status and text.

`rtly doctor --publish` exits 5 on a machine that cannot publish. On x86-64 Linux, `rtly doctor` also names the programs the project in this folder needs and which are missing.

## Help and exit codes

Help: `rtly help` lists the common commands and `rtly help commands` all of them. `rtly <command> --help` shows usage and flags, `rtly help <command>` the details, and `rtly help <topic>` covers names, trust, json, exit-codes and environment. Version: `rtly --version`. Every command honours `RTLY_HUB` for another hub address.

Exit codes:

```text
Exit codes:
  0  done
  1  the hub refused, or what you asked for does not exist or could not be written
  2  bad usage, an invalid RTLY_HUB, or no rtly.lock for a command that needs one
  3  a download, package or log proof failed verification
  4  the hub could not be reached, was busy or had a problem
  5  this machine cannot do it: not x86-64 Linux, or a program such as antt or bazel is missing
  6  a package in rtly.lock is not installed: run rtly fetch
  7  rtly recheck could not check every claimed proof, and none it checked failed
```
