# Release

The release workflow builds the archives with goreleaser and attaches them to the GitHub release of rattlery/rtly.
Nothing is uploaded elsewhere.

```text
https://github.com/rattlery/rtly/releases/latest/download/checksums.txt
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_amd64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_linux_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_darwin_arm64.tar.gz
https://github.com/rattlery/rtly/releases/latest/download/rtly_windows_amd64.zip
```

A fixed version lives under `releases/download/v<version>/` with the same file names.
`install.sh` and `install.ps1` read `RTLY_VERSION` (default `latest`), `RTLY_INSTALL` and `RTLY_BASE_URL`.
rattlery.com/install.sh serves `install.sh`.
`test-install.sh` serves a fake release from a local server and checks the install and the checksum refusal.
