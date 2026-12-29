# Require witnesses

A witness is a second signer that cosigns the hub's log from a separate system, after checking that each checkpoint extends the last. You can require witnesses of your own choice as well. The signed root file says which ones rtly requires and how many, and rtly remembers the newest root file it has seen. Each release also carries the root file of its day, which is the oldest one rtly accepts. To add yours, pass their keys with `--witness-key <key>` (repeatable) or put them in `rtly.toml` next to `rtly.lock`:

```toml
witness_keys = ["example.com/witness+0a1b2c3d+BASE64KEY"]
witness_quorum = 1
```

`add`, `fetch` and `verify` then refuse a checkpoint without that many valid cosignatures. When the newest checkpoint is still waiting for them, they use the last witnessed one, and refuse only what was published after it. The quorum defaults to all listed keys. A key written `<ed25519 key>|<ML-DSA-44 key>` is a post-quantum witness and needs both of its signatures. `RTLY_WITNESS_KEYS` and `RTLY_WITNESS_QUORUM` set your own requirement from the environment, which a project's `rtly.toml` can raise but never lower. Your number counts your own keys, or the witnesses rtly lists when you give none, never the project's.
