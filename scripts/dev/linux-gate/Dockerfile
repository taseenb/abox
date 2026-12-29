# The Linux gate container (DEVELOPMENT.md, Tests): Debian bookworm with the tools the suites and the golden replays
# use, Node and Go pinned to the versions abox ships and builds with, shellcheck, deadcode (the Go gate's dead-code
# guard) and an unprivileged user (the suites refuse root). scripts/dev/linux-gate/gate.sh builds it when the image is
# missing.
FROM debian:bookworm@sha256:b67460dbc208490b4a9bc304fbf64bdbba683ac535343686e2fe5639eeffd9e6

RUN apt-get update && apt-get install -y --no-install-recommends \
      bash coreutils util-linux tar gzip jq rsync python3 iproute2 procps findutils grep gawk sed git curl \
      ca-certificates openssl sudo hostname xz-utils dash file binutils libatomic1 \
    && rm -rf /var/lib/apt/lists/*

ARG NODE_VERSION=26.15.1
# the official SHA-256 sums of the two tarballs (nodejs.org/dist/vNODE_VERSION/SHASUMS256.txt)
ARG NODE_SHA256_ARM64=47740c479c839dec174bfffccda8207540211c4d33031759fa168472f2fa6420
ARG NODE_SHA256_X64=382e7f8a496c242fcfa2063d23d7904cb5b0629a6cb059e26548f047511e41ae
ARG GO_VERSION=1.27.5
# go.dev's SHA-256 sums (https://go.dev/dl/?mode=json); the privileged suite's Dockerfile pins the same
ARG GO_SHA256_ARM64=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
ARG GO_SHA256_AMD64=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
ARG SHELLCHECK_VERSION=0.11.0
# the SHA-256 sums of the release's two tarballs
ARG SHELLCHECK_SHA256_ARM64=12b331c1d2db6b9eb13cfca64306b1b157a86eb69db83023e261eaa7e7c14588
ARG SHELLCHECK_SHA256_AMD64=8c3be12b05d5c177a04c29e3c78ce89ac86f1595681cab149b65b97c4e227198
# golang.org/x/tools/cmd/deadcode: tests/go.test.sh pins the same version (and fails when this line and its own differ)
ARG DEADCODE_VERSION=v0.53.0
RUN arch=$(dpkg --print-architecture) \
    && case "$arch" in \
         arm64) n=arm64; g=arm64; s=aarch64; ns=$NODE_SHA256_ARM64; gs=$GO_SHA256_ARM64; ss=$SHELLCHECK_SHA256_ARM64 ;; \
         amd64) n=x64; g=amd64; s=x86_64; ns=$NODE_SHA256_X64; gs=$GO_SHA256_AMD64; ss=$SHELLCHECK_SHA256_AMD64 ;; \
         *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
       esac \
    && curl -fsSL -o /tmp/node.tar.xz "https://nodejs.org/dist/v$NODE_VERSION/node-v$NODE_VERSION-linux-$n.tar.xz" \
    && echo "$ns  /tmp/node.tar.xz" | sha256sum -c - \
    && tar -xJf /tmp/node.tar.xz -C /opt && rm /tmp/node.tar.xz \
    && ln -s "/opt/node-v$NODE_VERSION-linux-$n" /opt/node \
    && curl -fsSL -o /tmp/go.tar.gz "https://go.dev/dl/go$GO_VERSION.linux-$g.tar.gz" \
    && echo "$gs  /tmp/go.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/go.tar.gz -C /opt && rm /tmp/go.tar.gz \
    && curl -fsSL -o /tmp/shellcheck.tar.xz "https://github.com/koalaman/shellcheck/releases/download/v$SHELLCHECK_VERSION/shellcheck-v$SHELLCHECK_VERSION.linux.$s.tar.xz" \
    && echo "$ss  /tmp/shellcheck.tar.xz" | sha256sum -c - \
    && tar -xJf /tmp/shellcheck.tar.xz -C /tmp && rm /tmp/shellcheck.tar.xz \
    && install -m 0755 "/tmp/shellcheck-v$SHELLCHECK_VERSION/shellcheck" /usr/local/bin/shellcheck \
    && rm -rf "/tmp/shellcheck-v$SHELLCHECK_VERSION"

ENV PATH=/opt/go/bin:/opt/node/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin GOTOOLCHAIN=local
RUN GOBIN=/usr/local/bin go install golang.org/x/tools/cmd/deadcode@$DEADCODE_VERSION && go clean -cache -modcache
RUN useradd -m -u 1500 tester && git config --system --add safe.directory '*'
USER tester
# the cache volumes gate.sh mounts here start with this ownership (a volume created over a missing directory is root's)
RUN mkdir -p /home/tester/.npm /home/tester/.cache
WORKDIR /home/tester
