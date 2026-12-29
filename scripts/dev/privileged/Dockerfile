# The privileged suite's machine (tests/privileged.test.sh): Debian trixie with systemd as PID 1 (systemd 257), dbus and
# logind for linger and `systemctl --user`, python3 for the probe, nftables for the firewall, and Go pinned to the
# release abox builds with (the suite builds the test binary). scripts/dev/privileged/run.sh builds it when the image is
# missing and boots it as a throwaway container.
ARG BASE=debian:trixie@sha256:db311a288aef4e4e0a3c2c1de9a948150774c7a16ac449fc117c899faff8902c
FROM $BASE

RUN apt-get update && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus dbus-user-session libpam-systemd passwd login util-linux procps python3 \
      bash coreutils findutils grep gawk sed tar gzip xz-utils git curl ca-certificates jq iproute2 nftables \
    && rm -rf /var/lib/apt/lists/*

# the go line of cli/go.mod (the gate's Dockerfile pins the same)
ARG GO_VERSION=1.27.5
ARG GO_SHA256_ARM64=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
ARG GO_SHA256_AMD64=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
RUN arch=$(dpkg --print-architecture) \
    && case "$arch" in arm64) gs=$GO_SHA256_ARM64 ;; amd64) gs=$GO_SHA256_AMD64 ;; *) echo "unsupported architecture: $arch" >&2; exit 1 ;; esac \
    && curl -fsSL -o /tmp/go.tar.gz "https://go.dev/dl/go$GO_VERSION.linux-$arch.tar.gz" \
    && echo "$gs  /tmp/go.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/go.tar.gz -C /usr/local && rm /tmp/go.tar.gz

# units a container cannot run (no devices, no consoles, no kernel modules)
RUN systemctl mask systemd-udevd.service systemd-udevd-kernel.socket systemd-udevd-control.socket \
      systemd-modules-load.service systemd-firstboot.service getty.target console-getty.service \
      systemd-networkd-wait-online.service \
    && git config --system --add safe.directory '*'

ENV container=docker PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    GOTOOLCHAIN=local
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
