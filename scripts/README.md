# Release layout

The release workflow builds the archives with goreleaser and attaches them to the GitHub release.
Aurelio's infra tool copies the same files to files.rattlery.com.

```text
files.rattlery.com/rtly/<version>/checksums.txt
files.rattlery.com/rtly/<version>/rtly_linux_amd64.tar.gz
files.rattlery.com/rtly/<version>/rtly_linux_arm64.tar.gz
files.rattlery.com/rtly/<version>/rtly_darwin_arm64.tar.gz
files.rattlery.com/rtly/<version>/rtly_windows_amd64.zip
files.rattlery.com/rtly/latest/   (the same files as the newest version)
```

`<version>` is the tag without the leading v.
`install.sh` and `install.ps1` read `RTLY_VERSION` (default `latest`), `RTLY_INSTALL` and `RTLY_BASE_URL`.
`test-install.sh` serves a fake release from a local server and checks the install and the checksum refusal.
