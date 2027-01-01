# Use rtly

## Commands

Names under `github.com/acme` are stand-ins for real ones.

```sh
rtly init                               # start from an existing project, also one made for another tool
rtly init --agents                      # write AGENTS.md for coding agents, never over an existing one
rtly search semver                      # find packages (--json for scripts)
rtly search --functions sort            # find functions across packages
rtly info github.com/rattlery/semver    # licence, versions, dependencies, proofs (--json for scripts)
rtly docs github.com/rattlery/semver    # API with proof status (add an item, or --readme)
rtly info --functions github.com/rattlery/semver   # its functions, contracts and proof status
rtly add github.com/rattlery/semver     # add, lock and install
rtly add --dry-run github.com/rattlery/semver   # say what an add would do
rtly add github.com/rattlery/semver --to //:app   # and put it in the deps of that target
rtly add --dev github.com/rattlery/json         # for tests and tools, not for your users
rtly remove github.com/rattlery/semver  # drop it again
rtly tidy                               # packages nothing in the project names (--fix removes them)
rtly install github.com/acme/widgets    # build its program into ~/.local/bin (again to update)
rtly install --list                     # programs installed that way
rtly uninstall github.com/acme/widgets  # remove them
rtly run github.com/acme/widgets -- -v  # build and run its program once, without installing
rtly fetch                              # install everything in rtly.lock
rtly fetch --locked                     # the same for CI: fail if rtly.lock would change
rtly lock                               # make rtly.lock match rtly.toml (--check only checks)
rtly list                               # list packages with version, kind and licence
rtly update                             # move to newer versions, within the ranges
rtly audit --fix                        # move off yanked and advised versions
rtly audit --calls                      # which calls into packages rest on a proof
rtly licenses                           # licences of every package
rtly sbom > sbom.cdx.json               # CycloneDX bill of materials
rtly cache                              # size of the downloads, what rtly run built, the Bazel cache and the ready-made standard library (cache clean empties them)
rtly outdated --json                    # list newer versions
rtly tree --json                        # show the dependency tree
rtly tree --depth 1 --no-dev            # direct dependencies that your users get
rtly why github.com/rattlery/semver     # show why a package is there (--json too)
rtly vendor                             # copy archives into vendor/rtly
rtly override github.com/rattlery/hex ../hex   # build it from a folder (alone lists, --remove takes it back)
rtly verify                             # check installed packages against the log
rtly toolchain install                  # fetch the Rattle toolchain package
rtly toolchain install --bazelrc user.bazelrc   # make bazel use it, leaving MODULE.bazel as it is
rtly new myapp                          # create a project that uses packages, with AGENTS.md (--no-agents skips it)
rtly new myapp --bin                    # create a program of your own
rtly run -- world                       # build and run your project's program (in its folder, or name it: rtly run ./myapp)
rtly build                              # build your project's programs into executable files
rtly test                               # run your project's tests and check its proofs (-- passes arguments on)
rtly check                              # build and check proofs, without tests
rtly check --proofs                     # libraries and programs only, leaving out most test builds, so quicker
rtly claims --report                    # the same report from the claims build. It builds no programs, and names what it left out
rtly check --report                     # also write .rtly/report/report.{md,json,sarif}, for CI (SARIF paths start at the repository root)
rtly editor setup helix                 # make your editor start rtly lsp
rtly new github.com/acme/widgets        # create a project folder with AGENTS.md (--license L, default Apache-2.0; --no-agents skips AGENTS.md). Add the LICENSE file yourself
rtly pack --out bundle ...              # write archive and claims without a build (--prebuilt skips the source check)
rtly bump patch                           # raise the version in rattlery.json and MODULE.bazel (or minor, major, 1.2.0)
rtly publish                            # sign and publish your package
rtly publish --dry-run                  # list what would be uploaded and what is wrong, sending nothing
rtly publish --all                      # publish every package of the repository, dependencies first
rtly sign bundle/archive.tar.gz -o bundle/owner.sig   # sign offline with your owner key
rtly publish --archive bundle/archive.tar.gz --signature bundle/owner.sig   # upload that archive as it is, no prompt
rtly self update                        # replace rtly with the newest signed release (--check only looks)
rtly self install                       # Windows: install this rtly for you and list it in Installed apps
rtly toolchain list                     # installed toolchains and their size
rtly toolchain std                        # in a Bazel project: use Rattlery's ready-made standard library instead of proving it here
rtly toolchain std off                    # undo it; in a project that used it, this removes the library for every project (rtly cache clean if it never did), then run bazel clean in projects built with it
rtly toolchain remove 0.1.0             # delete one, saying so when this project uses it
rtly self uninstall                     # remove rtly, keeping settings, keys and on Linux and macOS your sign-in
rtly whoami                             # show the login saved on this device
rtly completion bash                    # tab completion of commands, flags and installed packages (PowerShell: rtly completion powershell | Out-String | Invoke-Expression)
```

`rtly login --remember` keeps you logged in on this device, in the system keychain, until you run `rtly logout`.

## Move from another tool

Run `rtly init` in a project that has a `maraca.toml`, a `Rattle.json`, or `BUILD` files without a `MODULE.bazel`. It writes the missing Bazel files and `rattlery.json`, and never changes the other tool's files.

A dependency is added from a folder of the same repository when the file points at it, or when that folder states the name with a version in the asked range. rtly shows those folders and asks first (`--yes` skips the question). A dependency known only by a bare name is never added: rtly suggests a command where it can.

Where `.gitignore` leaves out a new file, rtly adds an exception for it. At the root of a repository that only holds projects in subfolders, plain `rtly init` names them and writes nothing.

It writes every file or none. At the end it lists what it created and changed, and what it has no place for. A second run finishes what is missing.

## Programs

`rtly new <name> --bin` starts a program: `src/main.rt` with a proved function, and a `rattle_binary` in `BUILD.bazel`. In the project `rtly run` builds it and starts it with the arguments after `--`, and `rtly run ./folder` does the same from outside. A folder, named or the one you are in, picks the programs in it and below it, and one with none of its own takes those of the project. `rtly test` runs the test beside the function. With several programs it names them and takes `--bin`. `rtly build` builds them and prints where each executable file is, under `bazel-bin`. Both use your own Bazel settings, fetch what `rtly.lock` lists and is missing, and need x86-64 Linux, Bazel and gcc.

`rtly install <package>` fetches and checks a package as `rtly add` does, builds its program with Bazel, and copies the program to `--to`, `RTLY_INSTALL` or `~/.local/bin`. It needs x86-64 Linux, Bazel and gcc. With several programs it lists them and takes `--bin`. One in a test, example or benchmark folder needs `--bin` when there is another. It replaces a file it did not put there only with `--force`.

`rtly run <package>[@version] [--bin <name>] -- <args>` runs a program without installing it. Every run fetches and checks the package as `rtly install` does, with the same warnings. The first run of a version builds it and later runs start that build, which is kept in your user cache folder. It also builds again when a dependency of the package moves. The program gets the arguments after `--`, and its input, output and exit code are its own. rtly writes its own lines to standard error. Nothing goes into your project or onto your `PATH`.

## Editors

`rtly lsp` is the language server for `rtly.toml`, `rtly.lock`, `.rt` and `.antt` files. An editor starts it. Proofs, goals, tests and compiler errors need x86-64 Linux, so on Windows or a Mac open the folder in WSL or over Remote SSH.

For VS Code, install the [Rattlery extension](https://marketplace.visualstudio.com/items?itemName=rattlery.rattlery) with `ext install rattlery.rattlery`. rtly comes inside it.

For other editors, `rtly editor setup <editor>` writes the settings that start it, after showing them and asking. It knows `nvim`, `vim`, `helix`, `emacs`, `sublime`, `zed`, `kate` and `kakoune`, and says when an editor needs a plugin too. `--dry-run` only shows the settings and `--yes` writes them without asking.

Proofs, goals, tests and compiler errors run code from the project, so the editor runs them only in a folder you trust. Setup never trusts anything. In a project you wrote, or whose author you know, run `rtly editor trust`, or pick the code action "Trust this folder" on a `.rt` file. It covers that folder and everything in it. `rtly editor trusted` lists the folders and `rtly editor untrust` takes one back. The list is kept in your own rtly config folder, so a project cannot trust itself. VS Code uses its own workspace trust instead, and an editor that sends `"trusted": false` is never overruled.

Code actions on `.rt` files extract a function, variable or constant, inline one, change a function's signature and its calls, move an item to another module and add missing match arms or trait methods. Where an action cannot be sure of something, it says what to check after the change.

"Show what the macros expand to" opens what the macros outside function bodies write. It needs a trusted folder and x86-64 Linux. It builds the crates this one uses without proving them, so it says nothing about whether the code checks. The first run is slow. You can stop it from the editor.

Compiler errors show after a check. That check runs on save unless you choose otherwise. With `rattlery.check.on` set to `typing`, errors also show shortly after you stop typing, before you save. rtly checks a private copy of your project in your cache folder and writes nothing into your project. The copy stays while the editor runs, so that only what changed is written again. Your unsaved text is taken out after each check. The copy is removed when rtly stops, or at the next start if rtly was killed. It still checks on save. This pass only shows errors: it proves nothing and never marks anything as checked. A project with more than 5000 files or 32 MB to copy is not copied, and rtly says so once. The Bazel server for the copy can stay for up to ten idle minutes.

"Check this function" above a function, or as a command, tries the proofs of that function alone. The result names the function and marks neither the file nor the project as checked, so a full check can still fail. The compiler matches names by their start, so a function whose name starts the same way is tried with it, and the result says so.

Neither works yet in a Cargo Rattle project.

In the editor, these rules warn about your files. Each can be set to `off`, `hint` or `warning`:

- `always_true`: an `ensures` is always true, so it promises nothing.
- `no_result`: no `ensures` of a function says anything about its result.
- `contradiction`: the `requires` contradict each other, so no caller can meet them.
- `unsafe_code`: a function uses `unsafe` and states no contract.
- `axiom`: an AnTT axiom is assumed, not proved.
- `open_proof`: a `todo!`, `unimplemented!` or AnTT `?hole` is left open.

To allow one finding, put `// rattlery: allow(rule)` on its line or the line above (`--` in place of `//` also works). To set a rule for the project, write it in `rtly.toml`:

```toml
[lint]
open_proof = "off"
axiom = "hint"
```

The editor's own setting for a rule wins over `rtly.toml`.

## Package names

A package name is its full source address, such as `github.com/rattlery/hex`. The last part is the package and the rest is the owner. Where only one package in `rtly.lock` ends in `hex`, commands take `hex` alone.

## Ranges and the lockfile

`rtly add "github.com/acme/lib@^1.2"` keeps the range in `rtly.toml`. `^1.2`, `~1.2.3`, `>=1.0 <2` and `=1.2` work.

`rtly update` stays inside the range and says when something newer is outside it. `rtly update --latest github.com/acme/lib` takes it and rewrites the range. An exact pin stays exact at the new version.

An exact version such as `rtly add github.com/acme/lib@1.2.0` is kept as `=1.2.0`, so `update` leaves it there.

When packages ask for different versions of one package, `rtly.lock` holds the highest version asked for, as Bazel does. A higher version that is already locked stays. rtly warns and names every side when the version does not fit what one of them asked for. `rtly update` leaves a package that only other packages need at the version they ask for, and `rtly update github.com/acme/lib` moves it.

An exact pin of yours stays, with a warning. In a Bazel project rtly then writes a `single_version_override` into `MODULE.bazel`. Bazel builds the pinned version too, and rtly removes the line once nothing needs it.

`rtly override` points one dependency at a folder while you work on it. `add`, `remove`, `update`, `lock`, `verify` and `publish` still go by the version in `rtly.lock`, and say that the override is not used there. `publish` says so only when the package depends on it. A package that is not in `rtly.lock`, from a folder whose `rattlery.json` names it, goes into `MODULE.bazel` instead: a `bazel_dep` and a `local_path_override`, so two new packages in one repository can use each other. `--remove` takes those lines out again. If a `git pull` renames the module in `rtly.lock`, rtly says so and names the command that sets the override up again. `rtly override --remove` takes it back. On Windows it needs Developer Mode, for links.

`rtly lock` changes `rtly.lock` only as far as `rtly.toml` requires, or a newer `bazel_dep` line in `MODULE.bazel` asks. It takes that version into the lock, checked like any other, and leaves a module with your own override alone. A check that fails fails the run, as it fails `add`. A line stays, with a warning, when the hub does not have that version or cannot be reached, or when the version is outside the range in `rtly.toml`. `rtly fetch` warns when the two differ. `lock --check` also compares the rows with the signed log. It waits about 5 seconds at most for it and says when it could not ask. In CI use `rtly fetch --locked`.

In a Bazel project, `add` and `fetch` share one disk cache, `~/.cache/rtly/bazel-disk`, between your projects, so the Rattle standard library is built and proved once. rtly keeps it at about 20 GB, oldest first. `rtly fetch --locked` does not edit `.bazelrc`. To turn it off, put `common --disk_cache=` in `~/.bazelrc`, or name a cache of your own there.

`rtly run`, `build` and `install` use the same cache, so the standard library is proved once per toolchain version and machine. The first build can take several minutes and 17 GB of disk, and `run` or `install` of a package needs no project. In your own project `init`, `run`, `build` and `test` add the same line to `.bazelrc` as `add` does. `rtly cache` shows where it is and `rtly cache clean` empties it. rtly says so and builds without it when it cannot be written, belongs to another user, can be written by everyone, or has too little room for a new toolchain. `claims`, `publish` and `recheck` do not use it. Right after `claims` in the same folder, `publish` reuses that build. A proof is reused only when every input is the same, but anything that can write your files can write the cache, the build steps of a package you install included.

rtly before 0.13 cannot read a lock written by rtly 0.13: it says `unknown key "signed"`. Run `rtly self update` there, and do not delete the lock. Move everyone on a project, and its CI, together.

A project made by an older rtly still works. `rtly fetch --locked` passes on its lock and says that it has the old names. `rtly lock` writes the new ones. A command that rewrites `rtly.lock`, `rtly.toml` or `rattlery.json` with full names says so: commit those files.

`fetch`, `verify`, `add`, `update`, `remove`, `lock`, `vendor` and `audit --fix` also move the installed version that `rtly.lock` names to its new folder under `.rtly/pkgs/github.com`. Anything else under `.rtly/pkgs` stays where it is. A linked `.rtly/pkgs` stays a link, and rtly says that it writes where it points.

Project commands look upwards for `rtly.toml` or `rtly.lock`, as cargo does. They name the folder when it is not the current one. `add` prints the proof, trust and re-check state of each package. With several names it adds all of them or none. `.rtly` holds its own `.gitignore`, so installed packages stay out of git.

## Your own compiler

rtly downloads Rattlery's toolchain when it finds no compiler. The first time, at a terminal, it asks before it does: Enter downloads it, n stops, and Ctrl-C stops rtly. After 60 seconds without an answer it stops and does not keep that as a yes. It keeps a yes and does not ask again, and `rtly toolchain install` counts as one. In a script, CI, a coding agent, or with `--json` or `--yes`, nobody can be asked, so rtly downloads only when allowed and otherwise stops with the command to run. A yes is `rtly toolchain install`, an earlier yes on this machine, a Rattlery toolchain already installed, `download_compiler = true` or a `toolchain` pin in the project's `rtly.toml`, `download_compiler = true` in `rtly/config.toml`, or `--download-compiler` or `RTLY_DOWNLOAD_COMPILER=1` for one run. With a yes, `rtly new` and `rtly init` install at once without asking. `rtly init --ci` leaves the compiler to the workflow. Without one they ask at a terminal, print the command in a script, and give an agent the choice to put to you. rtly never writes `download_compiler` into a project itself. If you add it to `rtly.toml`, everyone on the project needs rtly 0.24 or newer, everywhere. `--local-compiler`, `RTLY_LOCAL_COMPILER=1`, or `local_compiler = true` in `rtly/config.toml` in your user config folder, makes it use only a compiler you built and never download ours. `RTLY_LOCAL_COMPILER=0` turns it off again for one run. The value in the file is `true` or `false` without quotes. rtly warns about a value or a file it cannot read and goes on with the default. Only a bad `local_compiler` stops it, and only right before a download. A Bazel project needs `RATTLE_HOME` set to your Rattle build, and [the toolchain page](https://rattlery.dev/toolchain) says how to build one. A project without Bazel can also use your `antt` on PATH.

`rtly toolchain compare` prints the sha256 of your `rattle` and `antt` beside those of our signed package, and `same` or `different`. Different is not an error: another Rattle commit, system or folder path can give other bytes. It reads our hashes from the newest installed toolchain, which may not be the newest published. Without one it asks before it downloads the package to read them, and installs nothing. A yes to that question counts for that one download and is not kept. A yes kept from before, or a setting above that allows downloads, counts too. The download stays in the cache until `rtly cache clean`. With the setting on it downloads nothing, so run `RTLY_LOCAL_COMPILER=0 rtly toolchain compare` then, or `$env:RTLY_LOCAL_COMPILER=0; rtly toolchain compare` in PowerShell.

## Notices

Behind a proxy that wants a login, a [package's environment](environments.md) does not get the user and password. `RTLY_PROXY_LOGIN=1`, or `proxy_login = true` in `rtly/config.toml` in your user config folder, passes them to the setup commands, which are the package's own programs. `RTLY_PROXY_LOGIN=0` turns it off again for one run. No file of a project or a package can turn it on.

Once a day, after a command on a terminal and outside CI, rtly says when there is a newer rtly or a locked package is newer, yanked or has an advisory. It asks the release page and the hub with plain reads. `RTLY_NO_UPDATE_NOTIFIER=1`, or `notices = false` in `rtly/config.toml` in your user config folder, turns it off. `--quiet` (`-q`) keeps only warnings and errors, and `NO_COLOR` turns colour off.

`rtly add` records what you asked for in `rtly.toml`. `rtly outdated` lists newer versions, `rtly tree` and `rtly why github.com/acme/lib` show where each package comes from, and `rtly update --dry-run` shows what an update would do. `rtly add --dry-run` does the same for an add. `rtly update` moves your packages to the newest version inside their range, and `--latest` goes past it. `rtly diff github.com/acme/lib 1.1.0 1.2.0` shows what changed in their contracts and proofs: a property that was proved and is not any more, more holes or axioms, or a contract that was reworded. `rtly diff --claims base.json head.json` compares two files written by `rtly claims --json` in the same way, without the hub. `update` warns when a new version weakens a contract.

`rtly add` and `rtly info` say when a package runs commands when you build (a `genrule`, a macro or rule that runs one) or uses code that is not Rattle (C files, `extern` blocks, compiled files, linked libraries), with the file and line. rtly reads the package's own files for this and runs nothing. `info` shows the hub's reading, else reads the installed package, else an archive already in the cache. It downloads nothing for this and says nothing without one of these. `add` does not read a package over 96 MiB: it uses the hub's reading, or points to `info`. Build files it cannot read are named too. `update` warns when the new version runs a command or uses such code that the old one did not, or changed a command or its script (a step that only moved or was renamed with the same command is not new), and when it brings in a package that does. A dry run compares only when the hub sends its own reading of the new version. None of this changes the exit code, and `--fail-on-weaker` does not count it. `--json` gives the whole reading as `build_code`, and for an update `build_code_new` and `build_code_compared`.

`rtly audit` checks rtly.lock against yanks, deprecated packages and the hub's advisory feed, lists every problem and exits 1 when it finds one. `rtly audit --fix` moves to a version without the problem, and a later update of another package does not go back below it. `add` and `update` print the same warnings for the version they install. `audit` also prints a note for each locked package with a proved contract that promises nothing, without changing its exit code. Publishers can give a yank a reason with `rtly yank github.com/acme/lib@1.2.0 --reason "leaks the token"`. A yanked version still installs when you name it, with a warning. It is skipped when none is named. Retire a package with `rtly deprecate github.com/acme/lib "moved" --successor github.com/acme/new`.

`allowed_licenses = ["Apache-2.0", "MIT"]` in `rtly.toml` lists the licences your project accepts. `rtly audit` then warns about each locked package whose licence the list does not cover, and about each with no known licence, such as one not installed. SPDX expressions are read as such: with `OR` one accepted licence is enough, with `AND` all must be, and `+` and `-or-later` accept later versions. An accepted licence also covers it `WITH` an exception. The warnings do not change the exit code. Everyone on a project with this key needs an rtly newer than 0.19.

`rtly audit --calls` also lists the functions of your locked packages that your own code calls. Those without a proved contract come first. Each line gives the number of calls and the first use. The contract column has four values:

- `proved`: the package claims the contract as proved.
- `not proved`: a contract is written but not claimed as proved.
- `none`: the function has no contract.
- `not known`: the claims could not be read, or a claim cannot be matched for certain. Two functions of one name in a file do that.

A claim about a whole crate, such as memory safety, does not count as a function's contract. The list comes from the sources and builds nothing. It follows `use` paths, aliases and re-exports.

A use it cannot resolve is named and counted, never guessed. A function passed as a value is one. Calls into `std`, `core` and `alloc` are skipped. Method calls such as `value.len()` are only counted, since only the compiler knows whose method it is.

Tests and generated code are left out. The exit code of `rtly audit` stays the same unless you ask for the failure below.

## Fail on a weaker contract

By default a weaker contract only prints a warning. A team that wants CI to fail writes this once in `rtly.toml`:

```toml
fail_on_weaker = true
```

`--fail-on-weaker` does the same for one run. Either way the exit code is 8, and the output names what got weaker, in which function, and how to go on. A new or changed build command, or new code that is not Rattle, does not count.

- `rtly diff` fails when the newer version weakens a contract or loses a proof.
- `rtly update` still writes the new versions, then fails. With `--dry-run` it writes nothing and fails.
- `rtly audit --calls` fails on a call to a function without a proved contract, and on a locked package that is not installed. Unresolved names and method calls are not judged.

Everyone on a project with this key needs an rtly that knows it. An older one refuses the file.

`rtly pack --out <folder> --name github.com/owner/name --version V --description T [--keywords a,b] --license L --toolchain H [--date YYYY-MM-DD] [--package folder] [--prebuilt] [dir]` writes `archive.tar.gz` and `claims.json` for the project in `dir` (the current folder by default) without building it. A packed bundle in the `--out` folder stays out of the archive: those two files and a `.sig` file of `rtly sign` beside them. It says so, and everything else in that folder goes in. It claims every `rattle_library` it can read, as the hub does, and says which ones it leaves out. `--package` is still taken but no longer narrows the claims. `--date` is needed for a GPL-family licence, and `--prebuilt` skips the source check and writes empty claims.

`rtly recheck github.com/acme/lib@1.2.0` proves a published version's claims again on your machine. Without a version it takes the latest and says which. It fetches the version and its claims through the signed log, so a claims file that does not match the log is refused. It runs the installed Rattle toolchain on the version and prints each claimed property with the status it reproduced. The run executes the package's proofs with the installed toolchain on your machine and is not sandboxed. If Rattlery has logged its own re-check, found by reading the log itself, it then says whether yours matches, names each property that differs and shows the compiler hash of your machine and of Rattlery, and says when they differ. A claim without a statement that fits both a proved property and an unproved one is not proved, and it says which statement is needed. `--json` prints each claim as JSON, and gives `rattlery_recheck`: `matches`, `differs`, `incomplete` when not every claim was checked, or `no_recheck` when the log holds no re-check of the version. A version that builds with Bazel is built with `bazel`, or tested when it has tests. Where every proof passes and tests do not, the claims count as reproduced and it names those tests, which `--json` lists as `tests_failed`. That build includes the Rattle standard library and usually takes about 10 minutes, about 10 GB of disk and 10 GB of memory. It works in the temp folder. When that is a memory disk or has too little room, and you did not set `TMPDIR`, it works in your user cache folder, says so and removes its files afterwards. It exits 7 when a claimed proof could not be checked, such as after a crash or the time limit, and names it with the reason. It exits 1 when a claimed proof does not reproduce or the result differs from Rattlery's, and 3 when the log holds a re-check but the hub does not serve its verdict intact. It needs x86-64 Linux, and for a Bazel version `bazel` and `gcc` on PATH. It writes `.rtly` in the current folder, its caches in your user cache folder and what it trusts of the log in your user config folder.

`rtly add` and `rtly update` take the newest version at once. There is no waiting period. When a version they bring in was proved with another Rattle compiler than yours, they say so in one line and still take it. `add` accepts several packages. Adding the package of the project itself works and warns that it now depends on itself. `rtly add github.com/acme/lib@1.2.0` installs exactly that version. `@0.3` is read as `^0.3` and `@latest` as no version. `remove` and `update` take several packages too.

Archives are kept once per machine in your user cache folder (`RTLY_CACHE` moves it), keyed by sha256 and re-checked on every read. `rtly vendor` copies the archives in `rtly.lock` and the signed log checkpoint into `vendor/rtly` to commit. `rtly fetch --offline` installs only from the cache and `vendor/rtly`, and only rows that the saved or vendored checkpoint covers. Run `rtly verify` once the hub is reachable.

`--offline`, or `RTLY_OFFLINE=1`, keeps rtly off the network. `add` takes only versions whose archive is in the cache or `vendor/rtly` and whose log proof an earlier online run saved. `run` starts only a version it has already built. A saved proof stays good when the log has grown since. rtly states the date of the yanks and warnings it has saved.

`verify` checks files, signatures, log proofs and countersignatures. Without the archive it compares the installed files with the sha256 in `rtly.lock`. It names each thing it could not check, counts only fully checked packages and then exits 4. Newer log state, disputes, yanks, advisories and key revocations are not asked for, so run again once online.

`install` stops Bazel's downloads and builds with the lockfile of the last online install of that version. `outdated` and `audit` need the network.

rtly itself has releases for Linux (x86-64 and ARM64), macOS (Apple silicon and Intel) and Windows, and `add`, `fetch` and `verify` run on them. The Rattle toolchain is for x86-64 Linux with AVX2 only, so `publish` runs only there. On such a machine, `publish`, `claims` and `recheck` fetch a missing toolchain themselves where the download is allowed, as [Your own compiler](#your-own-compiler) says. `rtly toolchain install` fetches the Rattle toolchain and its Bazel workspace after checking them against the signed log, and prints the `local_path_override` line for it where Bazel needs one. The line says `path = ".rtly/rattle"`. That is a link that `install` makes in the project and moves to each new toolchain. The line never changes and holds no home folder.

A cloned Bazel project needs no `rtly.lock` to be built. `rtly fetch` there has nothing to install: it says so in one line, names `rtly build` and exits 0. Where the project needs a toolchain step first, it lists the commands, each on its own line. When `MODULE.bazel` names Rattlery packages that nothing locks, Bazel downloads them itself, and `rtly verify` cannot check them until the owner commits `rtly.lock`. A project whose `MODULE.bazel` points rattle at a folder you do not have builds after `rtly toolchain install --bazelrc user.bazelrc`, with `MODULE.bazel` as it is. It writes two lines marked `# rtly`: an `--override_module` for this toolchain and the shared Bazel cache, which is left out when you set a cache yourself. The next run rewrites only those lines. When `.bazelrc` does not read the file, rtly prints the `try-import` line to add. The file holds a path of your machine, so rtly warns when git does not ignore it. To undo, delete the lines marked `# rtly` and the `try-import` line. For a file outside the project rtly warns that Bazel projects without Rattle which read it then fail. `publish` and `claims` run Bazel without your rc files and keep only the registry and Rust channel lines of `.bazelrc`. `recheck` keeps none.

The link leads to a copy of the workspace in `~/.rattle/workspaces`. A build never writes into the checked toolchain. After a fresh clone, run `rtly toolchain install` to make the link. `rtly new` makes the link at once when a toolchain is installed, and says when Bazel or gcc is missing. It lists the steps to a first build, which can take several minutes and 17 GB of disk, depending on the machine. A version already installed is not downloaded again. A changed one is repaired.

On Linux and macOS, `rtly self uninstall` lists what it removes and asks first (`--yes` answers, `--all` also signs out and deletes settings and keys). `toolchain list`, `toolchain remove` and `self uninstall` leave a toolchain rtly did not install, such as one from `cargo rattle`. Where rtly has installed one, it uses its own `antt` ahead of any on PATH. The toolchain is the package `github.com/rattlery/rattle-toolchain`, checked like any other, except that `min_tier` covers dependencies only. `rtly add` of it does not install `rattle` and `antt`: `rtly toolchain install` does. `rtly toolchain pin 0.1.1` writes `toolchain = "0.1.1"` to `rtly.toml`, and `install` then takes only that version.

## Test environments

A package whose tests need other programs, such as a database, can name an image for them in `.devcontainer/rtly/devcontainer.json`. `rtly test` and `rtly recheck` then run the tests in it. [Environments](environments.md) shows the file.

## What rtly sends

Each request to Rattlery (`api.rattlery.dev`, `files.rattlery.com` and `rattlery.dev`) carries a User-Agent like this one:

```text
rtly/0.15.0 (linux; amd64; ubuntu 24.04; ci=github; cmd=fetch)
```

It names the rtly version, the system and processor type, the CI service and the command. Rattlery counts these to see which systems to support. The line holds no user name, computer name, path, package name or lasting id. An unusual Linux is sent only as `linux`.

The language server (`rtly lsp`), and the rtly commands it starts, also name your editor and the extension's version at the end of the line:

```text
rtly/0.15.0 (linux; amd64; ubuntu 24.04; ci=none; cmd=lsp; editor=vscode 1.107.0; ext=0.2.0)
```

The editor is one of a fixed list, or `other`, and versions are numbers only. JetBrains editors send the rtly version only, unless you say yes to statistics in the plugin.

Set `RTLY_NO_STATS=1` or `DO_NOT_TRACK=1` to send only `rtly/0.15.0`. Any value works except empty, `0`, `false`, `no` and `off`. `stats = false` in `rtly/config.toml` in your user config folder does the same. Every other address, such as GitHub or your own `RTLY_HUB`, always gets only the version.

The request itself still says what you ask for, such as the package to download. `rtly login` and `rtly publish` also prove who you are with GitHub.

When `rtly init` moves a project from `maraca.toml`, it sends the name of each dependency without a source to maraca.dev, up to 30, to learn its repository. It then asks rattlery.dev for a package of that owner and name. It says so first, and `RTLY_OFFLINE=1` stops it.

## Use with an AI assistant

AI agents use rtly over MCP. `rtly mcp install` registers it and adds the rtly skill in the agents on your machine, asking about each, and `rtly mcp remove` undoes it. Any MCP client can also run `rtly mcp` as a stdio server.

Without a terminal `rtly mcp install` only lists the agents it found. `--all` or agent names set them up without questions, `--dry-run` shows what would change and `--json` prints it as JSON. `rtly help mcp` lists the names. A config that does not parse is left alone, and rtly prints what to paste into it. An agent that is not on the machine is not set up either.

`search_packages` finds packages or functions. `get_package`, `get_readme` and `get_contracts` read one package: its versions and proof results, its README, and what each function promises. `compare_versions` compares the contracts of two versions. On the source in your folder, `find_definition`, `find_uses` and `read_contracts` look things up, `check_promises` names the promises an edit dropped or changed since the last commit, and `read_goals` shows the open goals of the last `rtly check --json`. In a project, `list_dependencies`, `audit_dependencies`, `verify_dependencies`, `add_dependencies`, `remove_dependencies`, `update_dependencies` and `sync_dependencies` work on the packages it uses. For your own package there are `create_project`, `write_manifest`, `prove_package` and `publish_package`. `publish_package` is a dry run unless `confirm` holds the exact `name@version`. `get_login_status` shows the login and whether publishing lacks one or x86-64 Linux. `start_login` does what `rtly login --remember` does: the assistant gives you an address and a code, and only you can confirm them. `get_settings` shows the hub, mirror and trust settings and changes none.

## Find and add a package

`rtly search <words>` lists matching packages by full name with the newest version. It shows 20, and `--limit N` shows up to N. A mistyped word gets the site's "Did you mean". Search needs the network: offline it can only repeat a search made on this machine before. Pass that name to `rtly add`. A folder of a repository, such as `github.com/rattlery/seeds/hex`, also works where a published package came from it. A name without its owner, such as `rtly add semver` or `rtly info semver`, does nothing and names the packages called that. A name in rtly.lock or installed by rtly still works on its own. `remove`, `why`, `update`, `outdated`, `audit`, `install` and `run` answer from the project and look nothing up.

A version may be typed with a leading `v`, as the site shows it.

`rtly search --functions <text>` searches the functions of published packages and prints each one's package, version, name, signature, contract and proof status. `--limit` and `--json` work here too.

```sh
rtly search postgresql                          # find packages by word
rtly add github.com/rattlery/json               # JSON
rtly add github.com/iluebbe/coilson             # JSON, another parser
rtly add github.com/jrusso1020/rattle-pack      # HTTP/1.1 and PostgreSQL
rtly add github.com/danieljohnmorris/rattle-tls # TLS 1.3
```

`rtly add` takes Rattlery packages, not crates from crates.io. After `rtly add github.com/rattlery/semver`, your code can say `use semver::parse;`. [Add a dependency](https://rattlery.dev/guides/add-a-dependency) goes on to build, test and verify it.

Browse all packages at [rattlery.dev](https://rattlery.dev/search).

## Proof and trust

`rtly info` uses the words the site uses, and names two things apart. `search`, `add` and `update` join them into one status per package, the strongest fact first, such as `re-checked` or `proved by publisher, not re-checked (signed)`. Where a version is not re-checked in full, its tier follows in brackets. Proof is what was claimed or proved: `Proved by publisher`, `Proved at import`, `Partial`, `No proofs listed`, `Not checked` or `Failed`. Trust is the tier that `min_tier` compares: `imported`, `signed`, `ci-built` or `re-checked`. Rattlery's own re-check is also shown next to them. It reads `Re-checked` only when every claim was proved again, `Claims passed, package Partial` when every listed claim passed and the package is still Partial, `Re-checked: tests unevaluated` when every claim was proved again and tests did not pass on the server, and `Not all claims proved` otherwise. Before that it reads `Queued`, then `Being re-checked now` while the builder runs. With `min_tier`, re-checked covers the claims a version lists, not the whole package. rtly warns when the page shows Partial. A search result does not say proved for a package where no function has a proved contract.

rtly warns about a disputed version and takes it. With `refuse_disputed = true` in `rtly.toml`, `add`, `update`, `fetch` and `verify` refuse it instead, except offline, where only an answer saved earlier can refuse and `fetch --offline` asks nothing.

## When Rattlery is down

Every published file also lies on a mirror at another provider. When `files.rattlery.com` does not answer, rtly reads from the mirror and says so once. `add`, `fetch`, `install`, `verify`, `audit`, `toolchain install` and `toolchain std` go on, also when `api.rattlery.dev` is away. Archives, claims, the log and the signing keys are checked against signatures and hashes wherever they come from. The index, advisories and package pages are not signed, so with the hub and `files.rattlery.com` both away they may be old or incomplete. Searching and publishing need the hub.

`files_mirror = "https://..."` in `rtly.toml` names a mirror of your own, and `""` turns it off. Everyone on a project with this key needs rtly 0.16 or newer. `RTLY_MIRROR` does the same for one run. `rtly doctor` shows whether both hosts answer.

## Scripts

`add`, `remove`, `update`, `fetch`, `lock`, `list`, `licenses`, `cache`, `verify`, `audit`, `publish`, `doctor`, `new`, `init`, `vendor`, `logout` and `toolchain pin` take `--json`. They print one JSON object on stdout and everything else on stderr. `check`, `test`, `info`, `search`, `outdated`, `tree`, `sbom`, `diff`, `why`, `claims` and `toolchain install` print their own output, and the same error fields on a failure. `rtly add` lists its packages under `added`, with `already_present` true on one that was there before.

A failure adds `error.code`, `error.message` and `error.exit`. The codes do not change: `refused` (1), `usage` (2), `verify_failed` (3), `network` (4), `unsupported` (5), `not_installed` (6), `cannot_run` (7) and `weaker` (8). A missing package is `not_found` (1).

`audit` uses `problems_found` (1) when a locked package has a problem, and names the version that fixes it in `fixed`. With `allowed_licenses` it adds `license_warnings`, each with `name`, `version` and `license`, which is empty when unknown. With `--calls` it adds `calls`: the called functions in `packages`, and counts of what was left open.

`updated` lists every package that moved, with `from` and `to`, also when `add`, `remove` or `audit --fix` moved it. `lock` lists them in `changes`. `held_back` of `update` lists the packages that stay behind a newer version, which `latest` names. `add` and `info` give `trust_tier`, which is the word `min_tier` takes. `doctor` gives `checks`, each with a name, status and text.

`rtly doctor` marks what only publishing needs as `INFO`. In a folder with a package, or with `--publish`, it marks it as `WARN`. `rtly doctor --publish` exits 5 on a machine that cannot publish. `--json` gives the status `info` or `warn` to match. On x86-64 Linux, `rtly doctor` also names the programs the project in this folder needs and which are missing.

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
  5  this machine cannot do it: not x86-64 Linux with AVX2, or a program the command needs, such as bazel or gcc, is missing
  6  a package in rtly.lock is not installed: run rtly fetch
  7  rtly recheck could not check every claimed proof, and none it checked failed, or rtly test, check or toolchain std was stopped, or rtly test's environment could not run the tests
  8  you asked to fail on a weaker or unproved contract (--fail-on-weaker or fail_on_weaker), and there is one
```
