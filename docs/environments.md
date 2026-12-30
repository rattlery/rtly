# Test environments

A package whose tests need other programs, such as a database, names them in `.devcontainer/rtly/devcontainer.json`, at its root. Proofs and the build run as usual. The tests run in the image the file names.

```json
{
  // The image the tests run in.
  "image": "postgres:17",
  "onCreateCommand": "initdb -D /tmp/db",
  "postStartCommand": "pg_ctl -D /tmp/db -o '-k /tmp' -w start"
}
```

The file is JSON with comments, at most 64 KiB. These settings are read:

- `image`, which is required. A short name is a Docker Hub image.
- `containerEnv`, the environment variables of the container.
- `onCreateCommand`, `updateContentCommand`, `postCreateCommand` and `postStartCommand`, run in this order.
- `overrideCommand`. With `false` the image's own program starts.

A command is a string, run by `/bin/sh -c`, a list of arguments, run as it is, or an object of named commands. A file with `build`, `dockerFile`, `dockerComposeFile`, `features` or a `${...}` variable is not supported yet. Other settings are ignored, and `rtly` names them.

## What runs

- `rtly test` and `rtly recheck` need Docker or Podman. Without one, or with `--offline`, `rtly test` runs the tests without the environment, and `rtly recheck` skips them.
- Environments need a Bazel project.
- The setup commands and the tests are the package's own programs. `rtly` prints the image, the setup commands and the container settings, then runs them without asking. `--no-env` skips the environment.
- During setup the container has your network, including your local one and this machine's services.
- Setup commands get your proxy settings from the environment and Docker's `config.json`, without the proxy's user and password. `RTLY_PROXY_LOGIN=1`, or `proxy_login = true` in `rtly/config.toml` in your user config folder, passes those too. Tests get none. A proxy on this machine, such as on localhost, is left out.
- A setup command or test that fails exits 1, in `rtly recheck` too. Arguments after `--` run the tests without the environment, and `rtly test` says so.
- The package's files are copied to `/workspaces/package` in the container. These are the files its archive holds, so what git ignores is not there.
- Every test target of the package runs, except those tagged `manual`. After setup the container has no network.
- The `args` and `env` of a test in a `BUILD` file are not passed, so a test can end differently than under `bazel test`.
- When the environment cannot run the tests, such as with a full disk, a failed pull or, in `rtly recheck`, a failed test build, the tests are unevaluated. `rtly test` then exits 7, and `rtly recheck` keeps the exit code of its proofs.
- The image needs x86-64 and bash.

The folder `.devcontainer/rtly/` is published with the package, its dot files too. Every other file and folder that starts with a dot stays out. Put no secrets in it. Publish it with an rtly newer than 0.21, since older ones leave the folder out.

A test that passes there shows that it passed in the package's own environment, which the package wrote. Tests are not proofs.

Rattlery's server is currently limited to 30 minutes for setup and tests. If your package needs longer, write to <info@rattlery.dev>.
