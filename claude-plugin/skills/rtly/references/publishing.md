# Publishing with rtly

Publishing from your own machine needs x86-64 Linux with AVX2. It also needs a Rattle compiler: when rtly says there is none, ask the user, then run the command they picked. A Bazel project also needs bazel and gcc on PATH. Run `rtly doctor` to check. On Windows or a Mac, run `rtly init --ci` and `rtly publish --dry-run`. Show the user the list and what stays public for good. Only once they agree, commit, push and push the tag it names: CI publishes. `rtly publish --dry-run` shows the files, the claims stated in the source and the problems on any system. It builds and proves nothing.

Only a Bazel project, with MODULE.bazel in the folder or above it, gets proof claims.

## From a laptop

1. Run `rtly init` in the project folder. It writes rattlery.json from MODULE.bazel, LICENSE and the git remote. Check the name. Set a new version with `rtly bump <version>`. A version is never reused.
2. For publishing from their own machine only, ask the user to run `rtly login --remember` themselves, then wait until they say it is done. Never run it yourself. Over MCP you may call `start_login` instead: give them its address and code, which only they can confirm.
3. Run `rtly publish --dry-run`. It lists every file the upload will hold. Show the list to the user. Only once they agree, run `rtly publish --yes`. Run `rtly logout` afterwards if the device should not stay logged in.
4. A laptop login publishes under the user's own GitHub login and under organisations they are an admin of.

## From GitHub Actions or GitLab CI

Neither needs a login or a key. `rtly init --ci` writes the GitHub workflow, with rattlery/action and `id-token: write`, or the publish job in .gitlab-ci.yml for gitlab.com. A new publish workflow comes with a test run (`rtly test`) on pull requests and the default branch, and `rtly init --ci --test` adds it to a project that already publishes, without touching the publish workflow. It needs no secret, publishing does not wait for it, and the user can delete it. The CI identity proves who published, so no secret is stored. Show the user the dry run and wait for their yes before you push the tag. A pushed tag starts the publish: `git push` alone does not push tags, so run `git push origin v0.1.0`. At the hourly publish limit a GitHub Actions job waits up to 65 minutes, unless `RTLY_WAIT_FOR_LIMIT` is `0`. To prove pull requests without publishing, set `prove: true`. Full example: <https://rattlery.dev/publish-actions.md>

## After publishing

The version appears in the public log and on its package page with its proof claims. A version number cannot be reused. For the next one, run `rtly bump patch` (or `minor`, `major` or a version). It writes rattlery.json and MODULE.bazel and prints the tag command.
