# rtly

The Rattlery client: build, sign, publish, fetch and verify Rattle packages.

```sh
curl -fsSL https://rattlery.com/install.sh | sh
```

Commands:

```sh
rtly version
rtly login
rtly publish [--yes] [dir]
rtly yank <owner/name@version>
rtly unyank <owner/name@version>
rtly add <owner/name[@version]>
rtly fetch
rtly verify
rtly doctor
rtly mcp
```

Publishing runs on x86-64 Linux only.

Licensed under Apache-2.0. Report security problems as described in
[SECURITY.md](.github/SECURITY.md).
