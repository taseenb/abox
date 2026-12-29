# Changelog

What changes for the people who use abox, newest first: breaking changes, features, fixes and performance, one line each. While abox is in alpha,
a new version may break an old one, and its section says what to do.

## 0.45.1 (2026-12-29)

- **A restore backs up what it replaces.** `abox ext restore`, `abox restore` and the web UI first archive the data that an extension has, and `abox ext restore` prints the command that undoes the restore. If that backup fails, nothing is restored; `--no-backup` goes past it.
- Memory's image is `ghcr.io/taseenb/abox/hindsight`, the same image under this repository's name.

## 0.45.0 (2026-12-29)

- **Memory runs Hindsight 1.4.1**, and the agents' plugin is 0.10.1. An update of the box brings both, and Memory's database moves to the new version at the first start.
- **A restore of Memory replaces its database as a whole.** A backup from before an update restores cleanly, and one that fails leaves Memory as it was.

## 0.44.0 (2026-12-29)

The first public release. [README](README.md#status) says what works and what does not yet, and [ROADMAP](ROADMAP.md) what comes next.
