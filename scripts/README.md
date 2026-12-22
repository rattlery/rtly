# Release

The release workflow builds the archives and the MCPB bundles with goreleaser and attaches them to a draft release of rattlery/rtly, with the Homebrew formula and the winget manifests. Sending the manifests to microsoft/winget-pkgs is a manual step.

To ship, push the version tag, wait for the workflow, then sign and publish the draft with the root key:

```sh
go run ./cmd/rootsign release vX.Y.Z
```

It first checks that the release workflow built every file of the draft for that tag (`gh attestation verify`), then signs `checksums.txt` with the version, uploads `checksums.txt.sig` and publishes. It uses the stored root key, or `-key <file>` before the tag, and needs `gh` logged in with write access. Publishing starts the Homebrew update.

```text
https://github.com/rattlery/rtly/releases/latest/download/checksums.txt
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_amd64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_amd64.zip
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_amd64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_arm64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_arm64.mcpb
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_amd64.mcpb
```

A fixed version lives under `releases/download/v<version>/` with the same file names.
The install scripts are served by the hub at <https://rattlery.dev/install.sh> and <https://rattlery.dev/install.ps1>.
