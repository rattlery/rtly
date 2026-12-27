# What the badges mean

- Proved by publisher: the publisher's compiler reported every listed property proved.
- Re-checked: Rattlery's own builder proved them again. Every new version that claims proofs is queued for this. With `min_tier = "re-checked"` in rtly.toml, rtly adds only re-checked versions. re-checked covers the claims a version lists, not the whole package. rtly warns when the page shows Partial.
- Both cover the listed properties, not the whole library.
- Signed: the hub countersigned the log entry for this exact archive. Signatures are hybrid post-quantum and classical, and both must verify.
- Logged: the entry is in the public append-only log and its inclusion proof checks.

Signed and Logged show which archive was published, by whom or that Rattlery imported it, and that it has not changed since. They do not vouch for the code itself. `rtly verify` checks both on your machine.

## Imported packages

Rattlery copied an imported package from its public repository. Its author did not submit it. Tell the user. `get_package` says so in these words:

- The hint "Imported by Rattlery", and a `publisher` that starts with `import:`.
- `claims_source` "read from source by Rattlery": the claims were not stated by the author.
- `trust_tier` `imported`: not proved again in full. `re-checked`: Rattlery's builder proved the listed claims again. The package is still imported.
- `tier` `proved`, `partial` or `unchecked`. Unchecked: nobody has checked the claims yet.
- `recheck` `status` `rechecked`: the builder ran the proofs. `skipped`: it could not.

For an import, rtly shows `Partial` when the tier is `partial`, and `Not checked` when the tier is `unchecked` and the re-check was skipped. A `proved` and re-checked import, or another unchecked one, shows `Proved at import`. So `Proved at import` alone does not mean proved: for an unchecked package nobody has checked the claims. A `proved` import not yet re-checked shows `Proved by publisher`, though its author stated nothing. Go by `tier` and `recheck`.

Pages: <https://rattlery.dev/proved.md>, <https://rattlery.dev/signed.md>, <https://rattlery.dev/logged.md>
