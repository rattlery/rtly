# What the badges mean

- Proved by publisher: the publisher's compiler reported every listed property proved.
- Re-checked: Rattlery's own builder proved them again. Every new version that claims proofs is queued for this. With `min_tier = "re-checked"` in rtly.toml, rtly adds only re-checked versions. re-checked covers the claims a version lists, not the whole package. rtly warns when the page shows Partial.
- Both cover the listed properties, not the whole library.
- Signed: the hub countersigned the log entry for this exact archive. Signatures are hybrid post-quantum and classical, and both must verify.
- Logged: the entry is in the public append-only log and its inclusion proof checks.

Signed and Logged show who published which archive and that it has not changed since. They do not vouch for the code itself. `rtly verify` checks both on your machine.

Pages: <https://rattlery.dev/proved.md>, <https://rattlery.dev/signed.md>, <https://rattlery.dev/logged.md>
