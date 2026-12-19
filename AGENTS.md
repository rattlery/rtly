# rtly

The client of Rattlery, a package and proof-cache hub for Rattle. Go, Apache-2.0, public once it holds code.

## Where things are

| Path | What |
| --- | --- |
| cmd/rtly | The command. |
| tools/hookcheck | Commit guard and subject check used by the hooks. Self-contained, copied verbatim into the other Rattlery repos. |
| tools/hooks | Git hooks, copied into .git/hooks by `make hooks`. |
| .config | Linter configs. |

## Commands

- `make hooks TERMS=<file>` installs the hooks. TERMS is a file of private terms, one per line, kept outside the repo.
- `make gate` runs every check. The pre-push hook runs it.

## Hard rules

- Everything here is public from the first commit: no local paths, no private repo names, no private terms.
- Commit subjects are Conventional Commits.
- Never skip a hook and never point git at another hooks folder.
- Code carries almost no comments.
- Scripts are Go programs, never chains of shell.
- Every signature or key exchange this project defines is post-quantum hybrid: Ed25519 with ML-DSA-65, X25519 with ML-KEM-768. There is no classical-only path.
