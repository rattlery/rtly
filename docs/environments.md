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

- `rtly test` and `rtly recheck` need Docker or Podman. Without one, `rtly test` runs the tests without the environment, and `rtly recheck` skips them.
- The setup commands and the tests are the package's own programs. `rtly` prints the image and each setup command, then runs them without asking. `--no-env` skips the environment.
- The package's files are copied to `/workspaces/package` in the container. These are the files its archive holds, so what git ignores is not there.
- Every test target of the package runs, except those tagged `manual`. After setup the container has no network.
- The image needs x86-64 and bash.

The folder `.devcontainer/rtly/` is published with the package. Every other file and folder that starts with a dot stays out. Put no secrets in it.

A test that passes there shows that it passed in the package's own environment, which the package wrote. Tests are not proofs.

Rattlery's server is currently limited to 30 minutes for setup and tests. If your package needs longer, write to <info@rattlery.dev>.
