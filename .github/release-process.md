# Releases

## What a release carries

Each release since 0.10.0 has, for every platform:

- an archive with rtly and its licence, and an MCP bundle (`.mcpb`),
- an SPDX SBOM of the archive (`sbom_<archive>.spdx.json`),
- its SHA-256 in `checksums.txt`,

and for the release as a whole `checksums.txt.sig` and the Homebrew formula. Releases are immutable:
a published one cannot be edited or replaced.

## Verifying a release

`rtly self update` checks the signature on the checksums before it replaces anything. It is made with
our root key, which is post-quantum hybrid and is kept outside GitHub. Releases since 0.8.0 carry it.

To check how a file was built:

```bash
gh attestation verify rtly_linux_amd64.tar.gz --repo rattlery/rtly \
  --signer-workflow rattlery/rtly/.github/workflows/release.yml \
  --source-ref refs/tags/vX.Y.Z --deny-self-hosted-runners
```

It passes only if GitHub Actions built those bytes from this repository at that tag, by a `release.yml`
of this repository, on a GitHub-hosted runner.

## SLSA

Releases after 0.20.1 meet [SLSA Build Level 3](https://slsa.dev/spec/v1.2/build-track-basics).
Releases from 0.2.0 to 0.20.1 meet Level 2.

- The build runs on GitHub-hosted runners, in the reusable workflow `release.yml`. The certificate
  in the provenance names that workflow, so whatever calls it cannot change the steps.
- The job that builds has no signing token. A separate job receives the finished files and signs
  their provenance.
- The release build restores no Actions cache, so no earlier run can reach into it.
