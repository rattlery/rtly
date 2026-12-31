# Release

The release workflow (`on-tag.yml` calls `release.yml`) builds the archives and the MCPB bundles with goreleaser. It attaches them and the Homebrew formula to a draft release of rattlery/rtly. The winget manifests install the Windows zip with `rtly self install`.

To ship, first bump the version in every `plugin.json` on main (`make gate` refuses a new tag that disagrees), then push the version tag, wait for the workflow, then sign and publish the draft with the root key:

```sh
go run ./cmd/rootsign release vX.Y.Z
```

It first checks that the release workflow built every file of the draft for that tag (`gh attestation verify`), then signs `checksums.txt` with the version, uploads `checksums.txt.sig` and publishes. It uses the stored root key, or `-key <file>` before the tag, and needs `gh` logged in with write access. Publishing starts the updates of the Homebrew formula and the Scoop manifest in rattlery/homebrew-tap and of `nix/release.json` here, which the Nix flake reads.

## winget

After a release is published, one dispatch offers it to winget:

```sh
gh workflow run winget.yml
```

`-f version=X.Y.Z` names an older release than the newest, and `-f submit=false` only tests. The run does this:

1. It writes the manifests and validates, installs, upgrades and uninstalls with them on each Windows architecture the release has. If winget cannot be used on the arm64 runner, that leg only warns, and the pull request says arm64 was not installed.
2. From main only, it checks the signed checksums and the zips again, commits to the token account's fork of microsoft/winget-pkgs and opens the pull request. A version that winget already has, or that someone else has an open pull request for, is refused. Our own open pull request is left as it is, and the run goes on to watch it.
3. It watches the pull request for as long as one job may run, just under 6 hours. A merge is green, and so is a pull request still open at the end. A close without a merge, or a label that refuses it or waits for us, is red.

The pull request link is in the run summary. The listing texts and tags are in `cmd/tapupdate/listing.yaml`, and the release notes come from the release's text.

Set up once: a secret `WINGET_TOKEN` in the environment `winget`, limited to main. It is a classic token with only the `public_repo` scope and an expiry, since a fine-grained token cannot open that pull request. It belongs to an account with a fork of microsoft/winget-pkgs, which the run makes if it is missing. An account that owns nothing else keeps a stolen token harmless to other repos. That account signs Microsoft's contributor licence agreement once, by answering the bot on its first pull request.

A new version is live in winget only once Microsoft approves it, which took a week the first time. Never count an urgent fix as delivered through winget: `rtly self update` is the fast way.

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
