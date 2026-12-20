# rtly

The Rattlery client: build, sign, publish, fetch and verify Rattle packages.

Install on Linux and macOS (Apple silicon):

```sh
curl -fsSL https://rattlery.com/install.sh | sh
```

Install on Windows (x86-64), in PowerShell:

```powershell
irm https://rattlery.com/install.ps1 | iex
```

Both put rtly in your user folder and tell you if it is not on your PATH.

Commands:

```sh
rtly help [command]
rtly version
rtly login
rtly publish [--yes] [dir]
rtly yank <owner/name@version>
rtly unyank <owner/name@version>
rtly add <owner/name[@version]>
rtly fetch
rtly verify
rtly doctor
rtly mcp
```

`rtly --help` and `rtly <command> --help` give usage and the exit codes of each command. `rtly --version` prints the version.

The hub is `https://api.rattlery.dev`. Set `RTLY_HUB` to use another one.
`add` and `fetch` write `rtly.lock` and `.rtly/pkgs` in the current folder.
`publish` reads `rattlery.json` in the project folder.
Publishing runs on x86-64 Linux only.

Exit codes:

- 0 done
- 1 refused, busy (try again later), or the package or version does not exist
- 2 bad usage
- 3 verification failed
- 4 the hub could not be reached, or it had a problem
- 5 publishing is not possible on this system

Licensed under Apache-2.0. Report security problems as described in
[SECURITY.md](.github/SECURITY.md).
