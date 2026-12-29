#!/usr/bin/env bash
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-provision-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH"
trap 'rm -rf "$ROOT"' EXIT

ABOX_HOME="$ROOT/home/abox"
AGENTS_HOME="$ROOT/home/abox-agent"
ABOX_TREE="$ROOT/opt/abox"
ABOX_BIN="$ABOX_TREE/bin"
NODE_DIR="$ABOX_TREE/node/v26.15.1"
ETC="$ROOT/etc/abox"
SYSTEMD="$ROOT/etc/systemd/system"
CFG="$ETC/opencode/opencode.jsonc"
mkdir -p "$NODE_DIR/bin" "$ABOX_HOME" "$AGENTS_HOME" "$ETC" "$SYSTEMD"
export ABOX_HOME AGENTS_HOME ABOX_TREE ABOX_BIN ETC SYSTEMD CFG

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"
# shellcheck source=tests/lib/host.sh
. "$REPO/tests/lib/host.sh"

ln -s "$(command -v node)" "$NODE_DIR/bin/node"
cat > "$NODE_DIR/bin/npm" <<'EOF'
#!/bin/sh
mkdir -p node_modules/.bin
printf '#!/bin/sh\nexit 0\n' > node_modules/.bin/tsx
chmod 0755 node_modules/.bin/tsx
exit 0
EOF
chmod 0755 "$NODE_DIR/bin/npm"

echo "== 10-runtime (tool tree)"
bash "$REPO/tests/step.sh" runtime > "$ROOT/runtime.log" 2>&1 \
  || { cat "$ROOT/runtime.log"; fail "step 10 failed"; }
exists "$ABOX_BIN/abox"
missing "$ABOX_TREE/lib"
exists "$ABOX_TREE/runner/node_modules/.bin/tsx"
exists "$ABOX_TREE/config/prompts/triage.md"
jq -e '.repos == [] and .schema_version == 4 and .extensions == {}' "$ABOX_TREE/config/config.json" >/dev/null \
  || fail "the installed config fixture carries a repository or the wrong schema"
exists "$ROOT/usr/local/bin/abox"
[[ "$(readlink "$ROOT/usr/local/bin/abox")" == "$ABOX_BIN/abox" ]] || fail "CLI symlink is wrong"
version_out=$("$ABOX_BIN/abox" version)
grep -q '^abox ' <<<"$version_out" || fail "installed abox does not run"
# under ABOX_TEST the staged binary is the tree's test build (a release reads no test switch, so the world needs it)
testbuild=$(bash -c '. "$1/lib/bootstrap.sh" && abox_bootstrap_find "$1" && printf %s "$ABOX_BOOTSTRAP_BIN"' _ "$REPO") \
  || fail "no test build of this tree"
[[ "$testbuild" == "$REPO/dist/abox-testhooks_"* ]] || fail "under ABOX_TEST the bootstrap found $testbuild, not the test build"
cmp -s "$ABOX_BIN/abox" "$testbuild" || fail "the staged binary is not the tree's test build ($testbuild)"
# the release build ignores ABOX_TEST and ABOX_ROOT: it reads the box's own paths, never the test root's
release=$(ABOX_TEST=0 bash -c '. "$1/lib/bootstrap.sh" && abox_bootstrap_find "$1" && printf %s "$ABOX_BOOTSTRAP_BIN"' _ "$REPO") \
  || fail "no release build of this tree"
if "$release" internal paths >/dev/null 2>&1; then fail "the release build has the test build's internal operations"; fi
# (a box is a machine with /etc/abox/instance.json or /opt/abox/bin/abox: the test root has the second, this host neither;
# on a box the release build reads the box itself, so its status cannot tell the test root's paths from the host's)
if is_box; then
  box_skip "the release build's status off the test root (it reads this box's own paths)"
else
  if out=$("$release" status 2>&1); then fail "the release build read the test root: $out"; fi
  grep -qF '"status" runs on a box' <<<"$out" || fail "the release build under ABOX_TEST=1 ABOX_ROOT=$ROOT: $out"
fi
out=$("$ABOX_BIN/abox" status 2>&1) || true
if grep -qF 'runs on a box' <<<"$out"; then fail "the test build did not read ABOX_ROOT: $out"; fi
bash "$REPO/tests/step.sh" runtime > "$ROOT/runtime2.log" 2>&1 \
  || { cat "$ROOT/runtime2.log"; fail "step 10 is not idempotent"; }
ok "tool tree installs once and reruns safely"

write_config() {
  local file="$ETC/config.json"
  jq --argjson o "$ABOX_SEED_CONFIG" '
    .providers = $o.providers | .extensions.opencode.models = {default: $o.model, small: $o.small_model}
    | .repos = [{slug:"o/r", base:"dev", setup:["npm ci"], test:["npm test"], timeout_min:60, enabled:true}]
  ' "$REPO/config/config.json" > "$file"
}

echo "== 20-config twice"
write_config
bash "$REPO/tests/step.sh" config >/dev/null || fail "step 20 failed"
exists "$CFG"
exists "$ETC/opencode/AGENTS.md"
[[ ! -e "$ETC/opencode/skills" ]] || fail "abox ships no skill: $ETC/opencode/skills is there"
[[ ! -e "$AGENTS_HOME/.hindsight" ]] || fail "a box without Memory got ~/.hindsight"
grep -q '"model"' "$CFG" || fail "missing model in $CFG"
before=$(sha256sum "$CFG" | cut -d' ' -f1)
bash "$REPO/tests/step.sh" config >/dev/null || fail "step 20 rerun failed"
[[ "$before" == "$(sha256sum "$CFG" | cut -d' ' -f1)" ]] || fail "step 20 is not idempotent"
ok "config and baseline are idempotent, no shipped skill"

echo "== the managed config follows the deployed config"
jq '.providers.deepseek.models.pro = {modelID:"deepseek-pro",name:"DeepSeek Pro"}
    | .extensions.opencode.models.default = "deepseek/deepseek-pro"' "$ETC/config.json" > "$ROOT/next.json"
cp "$ROOT/next.json" "$ETC/config.json"
bash "$REPO/tests/step.sh" config >/dev/null || fail "step 20 re-render failed"
grep -q 'deepseek-pro' "$CFG" || fail "the rendered config ignored the deployed model change"
ok "a deployed change is rendered into the managed OpenCode config"

echo "== root never follows a link the agents planted in their home"
# The agents' account can plant a link where abox expects a directory (~/.cache -> /etc): ensure_dir must refuse it,
# or a chown/chmod through it would give the account the target.
victim="$ROOT/victim"
mkdir -p "$victim"
chmod 0755 "$victim"
mv "$AGENTS_HOME/.cache" "$ROOT/cache.saved"
ln -s "$victim" "$AGENTS_HOME/.cache"
if out=$(bash "$REPO/tests/step.sh" config 2>&1); then
  fail "step 20 went through a planted link at ~/.cache"
fi
grep -q "refusing to manage a symbolic link: $AGENTS_HOME/.cache" <<<"$out" || fail "no reason given: $out"
[[ "$(stat -c %a "$victim")" == 755 ]] || fail "the link's target was changed: $(stat -c %a "$victim")"
[[ -z "$(ls -A "$victim")" ]] || fail "a file was written through the link"
rm -f "$AGENTS_HOME/.cache"
mv "$ROOT/cache.saved" "$AGENTS_HOME/.cache"
bash "$REPO/tests/step.sh" config >/dev/null || fail "step 20 failed once the link was gone"
mv "$ABOX_HOME/.local" "$ROOT/local.saved"
ln -s "$victim" "$ABOX_HOME/.local"
if bash -c 'REPO=$1; source "$1/tests/paths.sh"; source "$1/tests/shims.sh"; ensure_dir abox abox 0755 "$ABOX_HOME/.local/state"' _ "$REPO" >/dev/null 2>&1; then
  fail "ensure_dir went through a link above the directory"
fi
[[ ! -e "$victim/state" && "$(stat -c %a "$victim")" == 755 ]] || fail "a directory was made or changed through ~/.local"
rm -f "$ABOX_HOME/.local"
mv "$ROOT/local.saved" "$ABOX_HOME/.local"
mkdir -p "$ROOT/bigdisk/data"
ln -s "$ROOT/bigdisk/data" "$ROOT/linked-data"
bash -c 'REPO=$1; source "$1/tests/paths.sh"; source "$1/tests/shims.sh"; ensure_dir root root 0750 "$2"' _ "$REPO" "$ROOT/linked-data" \
  || fail "a linked directory outside the service account's home was refused"
[[ -L "$ROOT/linked-data" && "$(stat -c %a "$ROOT/bigdisk/data")" == 750 ]] || fail "the linked data directory was not converged"
ok "a link in the service account's home stops the step, at the directory or above it; its target keeps its mode; an admin's link elsewhere is followed"

write_config

echo "== 30-agentd twice"
bash "$REPO/tests/step.sh" agentd >/dev/null || fail "step 30 failed"
exists "$ABOX_BIN/agentd-wrapper"
missing "$ABOX_BIN/opencode-server-wrapper" # the opencode extension's (extensions/opencode/bin/)
missing "$SYSTEMD/abox-opencode.service"     # the harness's unit: the opencode extension's add writes it
exists "$SYSTEMD/abox-agentd.service"
missing "$ROOT/usr/local/bin/dev-up"
missing "$ROOT/usr/local/bin/dev-down"
missing "$ABOX_BIN/dev-up"
missing "$ABOX_BIN/dev-down"
exists "$ETC/STANDBY"
bash "$REPO/tests/step.sh" agentd >/dev/null || fail "step 30 rerun failed"
ok "both services install idempotently"


echo "phase-2 staging script tests passed"
