# Roadmap

Where abox is going. It is a direction, not a promise, and it has no dates. The [README](README.md#status) says what works today.

## Principles

1. **Humans merge.** abox never merges and never pushes to a default branch.
2. **Agents never hold GitHub credentials.** A trusted daemon owns every write.
3. **A task's thread is a conversation.** People steer the work where they already talk. Code reads the commands, and no text of a message can run one by itself.
4. **No inbound ports.** The box asks GitHub for news, so it works behind any router. The web UI listens on the box alone and is reached over SSH. Nothing of abox uses the local network.
5. **Self-hosted, with no telemetry.** Your hardware, your keys.
6. **One box, one circle of trust.** The agents of a box can reach what is on it. Work that must be kept apart goes on another box.
7. **Isolation before throughput.** Runs share nothing that they need not share.
8. **The core stays small.** Everything about another product is an extension: added, updated and removed cleanly.
9. **It heals or rolls back.** An install or upgrade that fails leaves a working box, and an uninstall removes what abox added.
10. **Fast tests.** They run in parallel, and only those that a change needs.

## Next: 1.0

- A stable configuration and a tested path from each version to the next.
- The path from the install to a pull request, tested on every supported system.
- Codex and DeepSeek Harness as harnesses, beside Claude and OpenCode.

## Later, when somebody needs it

- Docker for the sessions of direct mode, which have none.
- Claude Code's background sessions in direct mode.
- A small model that shortens long threads and cleans untrusted text before the main agent reads them.
- Short-lived cloud credentials (AWS, Google Cloud, Azure) through a proven open-source tool.
- Repository secrets for remote MCP servers.
- A container or a small VM for each run, for people who need two circles of trust on one box.
- A PostgreSQL extension.
- Metrics for a monitoring stack of your own, off by default.

If you need one of these, say so in an issue: that is what moves it up.

## Not planned

- Any use of the local network.
- Starting work by assigning an issue to the bot.
- A hosted abox.
- Merging by itself, or pushing to a default branch.
- Boxes on Windows or macOS, or on Linux without systemd and apt.
- Webhooks and inbound ports.
