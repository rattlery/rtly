# rtly for Claude Code

Lets Claude work with Rattle packages for you: find them, add and update them, check them and publish your own with their proofs.

- A skill that teaches Claude the rtly commands.
- The `rtly mcp` server, so Claude can search, look up, add, verify and publish. Nothing is published until you confirm the name and version.

Both run the rtly installed on your machine. It fetches packages and their details from Rattlery and, when you publish, sends your package and its proof claims there. Each request also carries the rtly version, your system and the CPU architecture. See the [privacy policy](https://rattlery.dev/privacy).

## Install

Install [rtly](https://rattlery.dev/install), then in Claude Code:

    /plugin marketplace add rattlery/rtly
    /plugin install rtly@rattlery

For any other AI agent, run `rtly mcp install`.

Apache-2.0.
