# Release

The release workflow (`on-tag.yml` calls `release.yml`) builds the archives and the MCPB bundles with goreleaser. It attaches them and the Homebrew formula to a draft release of rattlery/rtly. The winget manifests install the Windows zip with `rtly self install`.

To ship, first bump the version in every `plugin.json` on main (`make gate` refuses a new tag that disagrees), then push the version tag, wait for the workflow, then sign and publish the draft with the root key:

```sh
go run ./cmd/rootsign release vX.Y.Z
```

It first checks that the release workflow built every file of the draft for that tag (`gh attestation verify`), then signs `checksums.txt` with the version, uploads `checksums.txt.sig` and publishes. It uses the stored root key, or `-key <file>` before the tag, and needs `gh` logged in with write access. Publishing starts the updates of the Homebrew formula and the Scoop manifest in rattlery/homebrew-tap and of `nix/release.json` here, which the Nix flake reads.

## winget

Every release ends with these steps, in this order:

1. Publish the release.
2. Run the winget job for it. It writes the manifests and installs, upgrades and uninstalls with them on a Windows runner.
3. Once that run has passed, run the command with its address, which ticks the pull request's test box.

```sh
gh workflow run winget.yml -f version=X.Y.Z
go run ./cmd/tapupdate winget vX.Y.Z --tested-run <address of the passed run>
```

It takes the zip's hash from the signed checksums, copies the newest manifests in microsoft/winget-pkgs for the new version, runs `winget validate`, pushes one branch to the fork Aureliolo/winget-pkgs with your `gh` login and prints the pull request. Read it, then run it again with `--submit` added to open it. `--dry-run <folder>` writes everything into the folder and pushes nothing.

A new version is live in winget only once Microsoft approves it, which took a week the first time. Never count an urgent fix as delivered through winget: `rtly self update` is the fast way.

It never runs in CI: a token that can open pull requests there could write to every public repo of its account.

## Downloads

```text
https://github.com/rattlery/rtly/releases/latest/download/checksums.txt
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_amd64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_amd64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_amd64.zip
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_arm64.zip
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_amd64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_arm64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_arm64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_amd64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_amd64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_arm64.mcpb
```

A fixed version lives under `releases/download/v<version>/` with the same file names.
The install scripts are served by the hub at <https://rattlery.dev/install.sh> and <https://rattlery.dev/install.ps1>.
