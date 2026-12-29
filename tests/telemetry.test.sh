#!/usr/bin/env bash
# Telemetry removal is an installation invariant: nothing is exported, reported, shared or fetched, and project config
# cannot lift the managed policy boundary.
set -euo pipefail

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$REPO"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

echo "== Hindsight exports nothing"
for line in \
  'OTEL_SDK_DISABLED=true' \
  'OTEL_TRACES_EXPORTER=none' \
  'OTEL_METRICS_EXPORTER=none' \
  'OTEL_LOGS_EXPORTER=none' \
  'HINDSIGHT_API_OTEL_TRACES_ENABLED=false'
do
  grep -qx "      - $line" extensions/hindsight/compose.yaml || fail "extensions/hindsight/compose.yaml's environment lacks: $line"
done
if grep -qE '^ *- (OTEL_EXPORTER_OTLP_ENDPOINT|HINDSIGHT_API_OTEL_EXPORTER_OTLP_ENDPOINT|OTEL_EXPORTER_OTLP_HEADERS|HINDSIGHT_API_OTEL_EXPORTER_OTLP_HEADERS)=.+' \
    extensions/hindsight/compose.yaml; then
  fail "an OTLP target or header is configured for Hindsight"
fi
ok "the OTel SDK, exporters and Hindsight tracing are off; no target is set"

echo "== OpenCode shares nothing and updates nothing"
jq -e '.share == "disabled"' extensions/opencode/config/managed.json >/dev/null \
  || fail "the managed OpenCode config does not disable sharing"
jq -e '.update == "disable"' extensions/opencode/config/managed.json >/dev/null \
  || fail "the managed OpenCode config does not disable updates"
ok "share=disabled and update=disable are in the managed config"

echo "== unit sandboxing is not optional"
for line in 'NoNewPrivileges=yes' 'ProtectSystem=strict' 'ProtectHome=read-only' \
            'PrivateDevices=yes' 'ProtectProc=invisible' \
            'CapabilityBoundingSet=' 'AmbientCapabilities=' 'RestrictRealtime=yes'; do
  grep -qx "$line" systemd/abox-agentd.service || fail "agentd unit lacks: $line"
done
grep -qx 'OOMPolicy=continue' systemd/abox-agentd.service || fail "agentd unit: a child that uses up the memory would stop every run (OOMPolicy=continue)"
# agentd reads /proc/meminfo for the live headroom check
grep -qx 'ProcSubset=pid' systemd/abox-agentd.service && fail "agentd unit hides /proc/meminfo (ProcSubset=pid)"
# Memory's unit: abox writes it from its manifest, in every extension service's sandbox (Go render tests)
ok "agentd and the OpenCode server keep the hardened posture"

echo "== the web unit is the most fenced of all, and holds nothing"
for line in 'NoNewPrivileges=yes' 'ProtectSystem=strict' 'ProtectHome=read-only' 'PrivateDevices=yes' 'PrivateTmp=yes' \
            'CapabilityBoundingSet=' 'AmbientCapabilities=' 'RestrictRealtime=yes' 'RestrictSUIDSGID=yes' \
            'RestrictNamespaces=yes' 'LockPersonality=yes' 'SystemCallArchitectures=native' \
            'ProtectKernelTunables=yes' 'ProtectKernelModules=yes' 'ProtectControlGroups=yes' 'RemoveIPC=yes' \
            'IPAddressDeny=any' 'IPAddressAllow=127.0.0.0/8 ::1' 'RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6' \
            'ProtectProc=invisible' 'ProcSubset=pid' 'MemoryMax=512M' 'TasksMax=256' 'CPUQuota=50%' 'UMask=0077'; do
  grep -qx "$line" systemd/abox-web.service || fail "web unit lacks: $line"
done
if grep -Eq '^(LoadCredential|LoadCredentialEncrypted|SetCredential|SetCredentialEncrypted|ImportCredential|EnvironmentFile)' systemd/abox-web.service; then
  fail "the web unit loads a credential or an environment file"
fi
grep -q '__ABOX_PROVIDER_CREDENTIALS__' systemd/abox-web.service && fail "the web unit asks for the provider keys"
# exactly one writable path: the unit's own StateDirectory
if grep -Eq '^(ReadWritePaths|ReadWriteDirectories|CacheDirectory|LogsDirectory|RuntimeDirectory|ConfigurationDirectory)=' systemd/abox-web.service; then
  fail "the web unit has a writable path besides its StateDirectory"
fi
[[ "$(grep -c '^StateDirectory=' systemd/abox-web.service)" == 1 ]] || fail "the web unit must have exactly one StateDirectory"
grep -qx 'StateDirectory=abox-web' systemd/abox-web.service || fail "the web unit's only writable path is not /var/lib/abox-web"
grep -qx 'StateDirectoryMode=0700' systemd/abox-web.service || fail "the web unit's directory is not 0700"
grep -qx 'Environment=ABOX_WEB_INDEX_DIR=/var/lib/abox-web' systemd/abox-web.service \
  || fail "the index directory is not the writable path"
grep -Eiq 'ABOX_WEB_(HOST|BIND|ADDR)' systemd/abox-web.service bin/web-wrapper && fail "something configures the bind address"
[[ "$(grep -ci 'ABOX_WEB_LISTEN' systemd/abox-web.service bin/web-wrapper | awk -F: '{s+=$2} END {print s}')" == 1 ]] \
  || fail "ABOX_WEB_LISTEN is set more than once, or by the wrapper"
grep -qx 'Environment=ABOX_WEB_LISTEN=stdin' systemd/abox-web.service || fail "the web unit does not take its socket on stdin"
grep -qx 'StandardInput=socket' systemd/abox-web.service || fail "the web unit's stdin is not its socket"
grep -qx 'Requires=abox-web.socket' systemd/abox-web.service || fail "the web unit does not require its socket"
[[ "$(grep -c '^Listen' systemd/abox-web.socket)" == 1 ]] || fail "the web socket must have exactly one listener"
grep -qx 'ListenStream=127.0.0.1:__ABOX_WEB_PORT__' systemd/abox-web.socket || fail "the web socket listens beyond 127.0.0.1"
grep -Eq '^(User|Group|SocketUser|SocketGroup)=' systemd/abox-web.socket && fail "the web socket is not root's"
for line in 'Service=abox-web.service' 'Accept=no' 'IPAddressDeny=any' 'IPAddressAllow=127.0.0.0/8 ::1'; do
  grep -qx "$line" systemd/abox-web.socket || fail "the web socket lacks: $line"
done
ok "the web unit: loopback fence, no credential, one writable directory; its port held by root's socket"

echo "== the agent/serve environment forces telemetry off"
for line in \
  'Environment=DO_NOT_TRACK=1' \
  'Environment=DISABLE_TELEMETRY=1' \
  'Environment=DISABLE_ERROR_REPORTING=1' \
  'Environment=OTEL_SDK_DISABLED=true'
do
  grep -qx "$line" systemd/abox-agentd.service || fail "abox-agentd.service lacks: $line"
  grep -qx "$line" systemd/abox-web.service || fail "abox-web.service lacks: $line"
done
# OpenCode's settings are its extension's alone: the core's units and wrappers run no OpenCode
for f in systemd/abox-agentd.service systemd/abox-web.service bin/agentd-wrapper bin/web-wrapper; do
  grep -q 'OPENCODE_' "$f" && fail "$f still names OPENCODE_*"
done
for line in \
  'Environment=DO_NOT_TRACK=1' \
  'Environment=DISABLE_TELEMETRY=1' \
  'Environment=DISABLE_ERROR_REPORTING=1' \
  'Environment=OTEL_SDK_DISABLED=true' \
  'Environment=OPENCODE_DISABLE_AUTOUPDATE=1' \
  'Environment=OPENCODE_DISABLE_PROJECT_CONFIG=1'
do
  kv=${line#Environment=}
  jq -e --arg k "${kv%%=*}" --arg v "${kv#*=}" '.services.opencode.env[$k] == $v' extensions/opencode/extension.json >/dev/null \
    || fail "the opencode extension's service lacks: $line"
done
if jq -e '.services.opencode.env.OPENCODE_DISABLE_MODELS_FETCH' extensions/opencode/extension.json >/dev/null; then
  fail "the opencode extension's service must not disable the model catalog refresh"
fi
for line in DO_NOT_TRACK DISABLE_TELEMETRY DISABLE_ERROR_REPORTING OTEL_SDK_DISABLED; do
  grep -qE "^(${line}=1|${line}=true|export .*${line})" bin/agentd-wrapper \
    || fail "agentd-wrapper does not export $line"
done
ok "every agent process starts with telemetry disabled"

echo "== the Hindsight plugin never self-updates"
jq -e '[.harness[].plugins[].config.content.autoUpdate] | length == 2 and all(. == false)' extensions/hindsight/extension.json >/dev/null \
  || fail "coding-agent.json allows the daily npm update check (each harness's plugin)"
ok "the memory plugin is pinned and never checks npm"

echo "== the coder child environment is scrubbed"
grep -q 'clean.DO_NOT_TRACK = "1"' contracts/lib/run.ts || fail "cleanEnv does not set DO_NOT_TRACK"
grep -q 'clean.DISABLE_TELEMETRY = "1"' contracts/lib/run.ts || fail "cleanEnv does not set DISABLE_TELEMETRY"
# the harness's own unit disables its project config (the shared cleanEnv names no harness)
grep -q '"OPENCODE_DISABLE_PROJECT_CONFIG": "1"' extensions/opencode/extension.json \
  || fail "the opencode unit does not disable project config"
ok "the coder cannot opt telemetry back in"

echo "== the coder cannot reach the credential directory"
for resource in \
  'shell:cat /run/credentials/*' \
  'shell:head * /run/credentials/*' \
  'shell:tail * /run/credentials/*' \
  'shell:less * /run/credentials/*' \
  'shell:more * /run/credentials/*' \
  'shell:grep * /run/credentials/*' \
  'shell:tr * /run/credentials/*' \
  'shell:awk * /run/credentials/*' \
  'shell:sed * /run/credentials/*' \
  'shell:od * /run/credentials/*' \
  'shell:xxd * /run/credentials/*' \
  'shell:strings * /run/credentials/*' \
  'shell:base64 * /run/credentials/*' \
  'shell:cp /run/credentials/* *' \
  'shell:cp * /run/credentials/*' \
  'shell:install /run/credentials/* *' \
  'shell:install * /run/credentials/*' \
  'shell:tar * /run/credentials/*' \
  'read:/run/credentials/*'
do
  jq -e --arg r "$resource" \
    '.policies[] | select(.action == "tool.use" and .resource == $r and .effect == "deny")' \
    extensions/opencode/config/managed.json >/dev/null \
    || fail "managed.json lacks the hard deny: $resource"
done
ok "shell readers of /run/credentials are denied"

echo "== the coder cannot read the run trails or the web index"
# agentd writes a masked trail per run and the web profile keeps a derived index. The coder could read them anyway
# (docs/security.md); the deny keeps the usual readers away and makes a probe fail fast.
for dir in trails web; do
  # shellcheck disable=SC2088 # the literal ~ of managed.json, not a path
  jq -e --arg r "~/.local/state/abox/$dir/*" \
    '.permissions[] | select(.action == "read" and .resource == $r and .effect == "deny")' \
    extensions/opencode/config/managed.json >/dev/null \
    || fail "managed.json permissions lack the read deny for ~/.local/state/abox/$dir/*"
  jq -e --arg r "read:*/.local/state/abox/$dir/*" \
    '.policies[] | select(.action == "tool.use" and .resource == $r and .effect == "deny")' \
    extensions/opencode/config/managed.json >/dev/null \
    || fail "managed.json policies lack the hard deny: read:*/.local/state/abox/$dir/*"
done
ok "the trails and the web index are denied to the file tool"


echo "telemetry tests passed"
