# rtly for Claude Code

Lets Claude work with Rattle packages for you: find them, add and update them, check them and publish your own with their proofs.

- A skill that teaches Claude the rtly commands.
- The `rtly mcp` server, so Claude can search, look up, add, verify and publish. Publishing is a dry run until Claude passes back the exact name and version. Claude is told to ask you first, but the server cannot check that it did.

A package is published from GitHub Actions or GitLab CI (gitlab.com) with no login or key, or from your own machine with a GitHub login (run `rtly login` yourself). Publishing runs on x86-64 Linux. Searching and installing need no login.

Both run the rtly installed on your machine. It fetches packages and their details from Rattlery and, when you publish, sends your package and its proof claims there. Each request also carries the rtly version, your system and the CPU architecture. See the [privacy policy](https://rattlery.dev/privacy).

## Example prompts

- "Find a Rattle package that parses JSON and add it to this project."
- "What do the contracts of github.com/rattlery/hex promise?"
- "Get this package ready to publish and show me the dry run."

## Install

Install [rtly](https://rattlery.dev/install), then in Claude Code:

    /plugin marketplace add rattlery/rtly
    /plugin install rtly@rattlery

For any other AI agent, run `rtly mcp install`.

Apache-2.0.
