---
title: Requirements
description: "What a box and your laptop need before you install: supported systems, an admin account, Docker, disk."
sidebar:
  order: 1
---

This page lists what you need before you install. Nothing here changes your machine.

**Prerequisites:** none.

## The box

| Need | Detail |
|---|---|
| System | Ubuntu 24.04 or 26.04 LTS, or Debian 12 or 13, with systemd and apt |
| Architecture | x86_64 or aarch64 |
| Admin account | An account with sudo (not root), reachable by SSH |
| Disk | At least 4 GiB free under `/opt`, or the install fails. Some extensions need more (below) |
| Network | No inbound port is needed but SSH, for the client |

Any other system fails the preflight check before abox changes anything. So does an LXC container whose systemd drops every service's credentials. This happens when a drop-in, such as OrbStack's `zzz-lxc-service.conf`, empties `LoadCredential=`. The message names the file and the fix. abox's firewall also needs a kernel with `nf_tables`, which the kernels of these systems have.

You can run the read-only preflight on the box yourself. Download the release's tree, check it and unpack it into a folder of its own:

```sh
dir=$(mktemp -d /tmp/abox.XXXXXX) && chmod 755 "$dir" && cd "$dir" && mkdir tree &&
  tag=$(basename "$(curl -fsSLo /dev/null -w '%{url_effective}' https://github.com/taseenb/abox/releases/latest)") &&
  base=https://github.com/taseenb/abox/releases/download/$tag &&
  curl -fsSL -O "$base/abox-${tag#v}-tree.tar.gz" -O "$base/SHA256SUMS" &&
  sha256sum --ignore-missing -c SHA256SUMS &&
  tar -xzf "abox-${tag#v}-tree.tar.gz" -C tree && cd tree &&
  sudo ./install.sh --check
```

Each line runs only if the one before it worked, and `mktemp` makes a new folder that is yours alone to change. Use a folder that every account can read, such as this one in `/tmp`, and not a home, `/root` or `/run/user`. The extensions' code reads the release from a sandbox, so the installer refuses a folder that the sandbox cannot read.

To install from here, see [Install on the box itself](/docs/installation/install-a-box/#install-on-the-box-itself).

## Docker

abox installs Docker only when an extension needs it. The `docker` extension needs it, and so does `hindsight` (Memory), which installs it. abox reuses a Docker CE that is already there. The distribution's `docker.io` package stops the install, so remove it first.

Memory needs about 2 GiB of RAM and 4 GiB of disk. When an extension you choose needs disk space, the preflight warns if the free space is below 12 GiB plus what the extensions need.

## Your laptop (the client)

macOS or Linux, arm64 or amd64, with `ssh`. The one-line client install also needs `curl`.

**Next:** [The client on macOS and Linux](/docs/installation/client/)
