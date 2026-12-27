# rtly

The client of Rattlery, a package and proof-cache hub for Rattle. Go, Apache-2.0.

## Where things are

| Path | What |
| --- | --- |
| cmd/rtly | The command. |
| .config | Linter configs. |

## Commands

- `make gate` runs format, lint, text, module and licence checks. The pre-push hook runs it.
- `make test` runs the whole test suite. CI runs the same tests in parallel parts on Linux and Windows before a merge.

## Hard rules

- Everything here is public from the first commit: no local paths, no private repo names, no private terms.
- Commit subjects are Conventional Commits.
- Never skip a hook and never point git at another hooks folder.
- Code carries almost no comments.
- Scripts are Go programs, never chains of shell.
- Every signature or key exchange this project defines is post-quantum hybrid: Ed25519 with ML-DSA-65, X25519 with ML-KEM-768. There is no classical-only path.
