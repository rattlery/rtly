# rtly commands

- `rtly add github.com/<owner>/<name>[@<version>]`: resolve a package, check it, unpack it to `.rtly/pkgs/github.com/<owner>/<name>/<version>`, do the same for its dependencies and add them to rtly.lock. Adding the project's own package works and warns that it now depends on itself. Without a version it takes the newest one that is not yanked. It takes several packages, and ranges such as `"github.com/<owner>/<name>@^1.2"`. An exact version stays exact. `--dry-run` says what it would do and changes nothing in the project. `--dev` adds it for tests and tools only (`dev_dependency = True` in MODULE.bazel): people who use the package do not get it. `--to //:target` puts it in that target's deps in the BUILD file. With one library in the package and one Rattle target with a plain deps list, or none, in the project it does so without the flag, but never with `--dev`. A target without a deps list gets one. A `rattle_test` can have no deps, so for one the package goes into the `test_deps` of the library it tests. A `--to` that names no target changes nothing. When `--to` cannot be done for another reason, the package is added all the same. Both exit 1.
- `rtly search <words>`: find packages and see which are deprecated. `rtly info github.com/<owner>/<name>`: deprecation, licence, versions, dependencies, proofs and re-check. Installs nothing.
- `rtly docs github.com/<owner>/<name>[@<version>] [item]`: its functions and types with signatures and proof status. Add an item for its contract and doc text, or `--readme`.
- `rtly outdated [github.com/<owner>/<name>]`: list newer versions. `rtly update [github.com/<owner>/<name>]... [--latest] [--dry-run]`: move to the newest version inside the ranges in rtly.toml, or past them with `--latest`.
- `rtly audit [github.com/<owner>/<name>] [--fix]`: list yanked, deprecated and advised versions. Exits 1 when a problem is left.
- `rtly lock [--check]`: make rtly.lock match rtly.toml without moving other versions. `rtly list`: list what is locked.
- `rtly remove github.com/<owner>/<name>...`: remove packages from rtly.lock and .rtly/pkgs, its bazel_dep line and its entries in plain deps lists. A package that another one needs stays.
- `rtly tidy`: list the packages in MODULE.bazel that no file of the project names, and remove them with `--fix` (`--json` too). One that may be used stays, with the reason.
- `rtly override github.com/<owner>/<name> <folder>`: make Bazel build that package from a local folder. `rtly override` lists them, `--remove` takes one back, and lock commands, verify and publish keep to the locked version and say so.
- `--offline` or `RTLY_OFFLINE=1`: ask nothing over the network. `add` takes only cached versions with a saved log proof. `verify` names what it could not check and then exits 4.
- `rtly fetch [--locked] [--offline]`: install every locked package. It replaces installed files that differ from the logged archive. `--locked` fails when rtly.lock is out of date, for CI.
- `rtly verify`: check the archive hash, the log entry signature and the inclusion proof of every locked package, from any folder of the project.
- `rtly new <name> [--bin]`: start a project that uses packages and is not published, in a folder of that name. With `--bin` it is a program with a `main`. It also writes AGENTS.md, instructions for coding agents. Tell the user. `--no-agents` leaves it out.
- `rtly run [<folder>] [--bin <name>] -- <args>`: build and run the program of your own project.
- `rtly build [<folder>] [--bin <name>]`: build the project's programs and print where the executable files are.
- `rtly new github.com/<owner>/<name> [--license L] [--no-agents]`: start a new package in a folder named after it. The licence is named in rattlery.json only: the user adds the LICENSE file. It also writes AGENTS.md, instructions for coding agents. Tell the user. `--no-agents` leaves it out.
- `rtly init [--ci] [dir]`: write rattlery.json. With `--ci` also the publish workflow, on any system.
- `rtly bump <patch|minor|major|version>`: raise the version in rattlery.json and MODULE.bazel and print the tag command (`--json` too).
- `rtly publish [--yes] [--dry-run] [dir]`: pack the folder, list the files, ask [y/N], log in, build and prove with antt or Bazel, and upload. `--dry-run` works on any system. It builds, proves and sends nothing. Without a terminal pass `--yes`, and only after the user approved the file list.
- `rtly publish --all [--yes] [--dry-run] [dir]`: publish every package of the repository or of dir, each after those it needs, with one question. `--dry-run` shows the order and what would stop.
- `rtly login`: log in with GitHub. The user runs it themselves, only when publishing from their own machine. Never run it yourself.
- `rtly yank github.com/<owner>/<name>@<version> [--reason TEXT]` and `rtly unyank github.com/<owner>/<name>@<version>`: mark a version yanked, or undo it. Logged. Only with the user's say.
- `rtly mcp`: an MCP server on standard input and output with search_packages, get_package, get_readme, get_contracts, compare_versions, list_dependencies, audit_dependencies, verify_dependencies, add_dependencies, remove_dependencies, update_dependencies, sync_dependencies, write_manifest, prove_package and publish_package. `publish_package` is a dry run unless `confirm` holds the exact name@version. With `all` it covers every package of the repository, and `confirm` lists each name@version, separated by commas. To add it to Claude Code: `claude mcp add rtly -- rtly mcp`.
- `rtly install github.com/<owner>/<name>`: build a package's program with Bazel and put it in your bin folder. Installing runs the package's own code on this machine: ask the user first. `rtly uninstall github.com/<owner>/<name>`: remove it.
- `rtly run github.com/<owner>/<name>[@<version>] [--bin <name>] -- <args>`: build a package's program and run it without installing it. It is not an MCP tool: it runs downloaded code with your input and output, so run it from the shell, where the user's permission rules apply. It runs the package's own code on this machine: ask the user first.
- `rtly tree`, `rtly why github.com/<owner>/<name>`, `rtly licenses` and `rtly sbom`: the dependency tree (`rtly tree --depth <n>` limits the levels, `--no-dev` leaves out development dependencies), why a package is locked, the licences and a CycloneDX bill of materials.
- `rtly diff github.com/<owner>/<name> <old> <new>`: what changed in contracts and claims between two versions. `rtly diff --claims base.json head.json` compares two files from `rtly claims --json`.
- `rtly vendor`: copy the locked archives into vendor/rtly. `rtly cache [dir|info|clean]`: the download cache, the programs `rtly run` built and the Bazel disk cache of builds and proofs that `add`, `fetch`, `run`, `build` and `install` share. `claims`, `recheck` and `publish` do not read it.
- `rtly claims [dir]`: run the proofs and show what publish would claim. `rtly recheck github.com/<owner>/<name>[@<version>]`: prove a published version again on your machine, the latest if none is named. A Bazel version usually takes about 10 minutes, about 10 GB of disk and 10 GB of memory.
- `rtly pack`, `rtly sign` and `rtly key`: archive without building, sign offline with an owner key, and make one.
- `rtly deprecate` and `rtly undeprecate`: mark a whole package, or undo it. `rtly link` and `rtly unlink`: let a GitLab namespace publish github.com names, which a gitlab.com name does not need. Only with the user's say.
- `rtly whoami` and `rtly logout`: show or forget the remembered login.
- `rtly toolchain install|pin|list|remove`: the verified Rattle toolchain. `rtly toolchain install --bazelrc user.bazelrc` writes the lines that make Bazel use it and leaves MODULE.bazel as it is. `rtly completion <shell>`: tab completion.
- `rtly self update [--check]`: replace rtly with the newest signed release. Without `--check`, only after the user said yes.
- `rtly self install` and `rtly self uninstall`: install or remove this rtly. Settings and keys stay. Only with the user's say.
- `rtly doctor`: report the system. `rtly version`: print the version. `rtly help <command>`: details.

## Exit codes

- 0: done.
- 1: the hub refused, the package or version does not exist, or a local file is missing or could not be written. Read the message.
- 2: wrong usage, an invalid RTLY_HUB, or no rtly.lock for a command that needs one. From publish: the user did not answer y.
- 3: a download, package or log proof failed verification.
- 4: the hub could not be reached, was busy or had a problem. Retry later.
- 5: this machine cannot do it: not x86-64 Linux with AVX2, or a program such as bazel or gcc is missing. Run `rtly doctor`.
- 6: a package in rtly.lock is not installed. Run `rtly fetch`.
- 7: recheck could not check every claimed proof, and none it checked failed. The message names the reason.
