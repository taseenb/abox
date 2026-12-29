#!/usr/bin/env bash
# Managed OpenCode v2 config: root-owned tree, native providers/model keys, JSONC and pinned-schema validation
# (offline), the admin allowlist, repo CLI edits, a dry-run apply that changes nothing.
# shellcheck disable=SC2046,SC2207 # credential-args.sh: one word per line, split on purpose
set -euo pipefail
export ABOX_SEED_CONFIG='{"providers":{"deepseek":{"env":["DEEPSEEK_API_KEY"],"settings":{"baseURL":"https://api.deepseek.com"},"models":{"flash":{"modelID":"deepseek-flash","name":"DeepSeek Flash"}}}},"model":"deepseek/deepseek-flash","small_model":"deepseek/deepseek-flash"}'

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STUBS="$REPO/tests/stubs"
ROOT=$(mktemp -d /tmp/abox-opencode-test.XXXXXX)
export ABOX_ROOT="$ROOT" ABOX_TEST=1 ABOX_TEST_PATH="$STUBS" TEST_LOG="$ROOT/test.log"
export PATH="$STUBS:$PATH" ABOX_ADMIN_USER=tester
trap 'rm -rf "$ROOT"' EXIT
HOME="$ROOT/home/tester"
export HOME
mkdir -p "$HOME" "$ROOT/etc"
printf 'root:x:0:0:root:/root:/bin/bash\ntester:x:1000:1000::%s:/bin/bash\n' "$HOME" > "$ROOT/etc/passwd"
printf 'root:x:0:\ntester:x:1000:\n' > "$ROOT/etc/group"
printf 'github_token=fake-gh-token-test\nprovider_deepseek=fake-llm-key-test\n' > "$ROOT/test-secrets.env"

# shellcheck source=tests/lib/assert.sh
. "$REPO/tests/lib/assert.sh"

bash "$REPO/install.sh" --admin-user tester $(bash "$REPO/tests/lib/credential-args.sh" "$ROOT/test-secrets.env") >/dev/null 2>&1 \
  || fail "install failed"
CLI="$ROOT/opt/abox/bin/abox"
SRC="$HOME/.abox/config.json"
CFG="$ROOT/etc/abox/opencode/opencode.jsonc"
SCHEMA="$ROOT/opt/abox/extensions/opencode/config/opencode.schema.json"
CHECK="$REPO/runner/node_modules/.bin/tsx"
CHECKER="$REPO/runner/src/configcheck.ts"

echo "== the managed tree is root-owned and complete"
exists "$CFG"
exists "$ROOT/etc/abox/opencode/AGENTS.md"
exists "$ROOT/etc/abox/opencode/agents/triage.md"
[[ ! -e "$ROOT/etc/abox/opencode/skills" ]] || fail "abox ships no skill"
exists "$SCHEMA"
[[ "$(stat -c %a "$CFG")" == "444" ]] || fail "the managed config is not 0444"
ok "config, rules, agents and the pinned schema are installed, no shipped skill"

echo "== the rendered config is native v2 and offline-valid"
"$CHECK" "$CHECKER" "$CFG" "$SCHEMA" >/dev/null \
  || fail "the rendered config failed JSONC+schema validation"
compact=$(node -e '
  const fs=require("fs"); const {parse}=require(process.argv[1]);
  const v=parse(fs.readFileSync(process.argv[2],"utf8"),[],{allowTrailingComma:true});
  process.stdout.write(JSON.stringify(v));
' "$REPO/runner/node_modules/jsonc-parser" "$CFG")
jq -e '.providers.deepseek.settings.baseURL == "https://api.deepseek.com"' <<<"$compact" >/dev/null \
  || fail "providers/baseURL was not rendered"
jq -e '.model == "deepseek/deepseek-flash" and .agents.title.model == "deepseek/deepseek-flash"' <<<"$compact" >/dev/null \
  || fail "model/small_model were not rendered natively"
jq -e '.share == "disabled" and .update == "disable"' <<<"$compact" >/dev/null \
  || fail "share/update are not disabled"
jq -e --arg d "$ROOT/etc/abox/opencode" --arg s "$ROOT/home/abox-agent/.agents/skills" \
  '.instructions == [$d + "/AGENTS.md"] and .skills == [$s]' <<<"$compact" >/dev/null \
  || fail "instructions do not point at the managed tree, or skills at the skills store"
jq -e '(.policies | length > 0) and (.permissions | length > 0)' <<<"$compact" >/dev/null \
  || fail "the hard policies/permissions are missing"
jq -e '
  [.policies[].resource] as $r
  | ($r | index("shell:env *")) and ($r | index("shell:printenv *"))
    and ($r | index("read:/proc/*/environ")) and ($r | index("read:/proc/*/cmdline"))
' <<<"$compact" >/dev/null || fail "env/printenv/proc denies are missing"
ok "native providers/model, policies and rules are rendered"

# The policy list is a narrow blocklist, not a sandbox: keep the broad bans out, including Git fetch/pull/merge/push.
jq -e '
  [.policies[].resource] as $r
  | (["shell:curl *", "shell:wget *", "shell:nc *", "shell:ssh *", "shell:scp *",
      "shell:docker *", "shell:systemctl *", "shell:loginctl *",
      "shell:git push", "shell:git push *", "shell:git merge", "shell:git merge *",
      "shell:git pull", "shell:git pull *", "shell:git remote *",
      "shell:git config --global *", "shell:gh", "shell:gh *",
      "external_directory:*", "webfetch:*", "websearch:*"]
     | map(select(. as $ban | ($r | index($ban)) != null))
     | length) == 0
' <<<"$compact" >/dev/null || fail "a broad tool ban is still present"
ok "common development tools are not blocked"

echo "== the validator rejects what OpenCode silently ignores"
printf '{ invalid\n' > "$ROOT/bad.jsonc"
if "$CHECK" "$CHECKER" "$ROOT/bad.jsonc" "$SCHEMA" > "$ROOT/out" 2>&1; then
  fail "invalid JSONC passed validation"
fi
grep -q 'JSONC parse error' "$ROOT/out" || fail "the parse error was not reported"
printf '{"model":"bad"}\n' > "$ROOT/badmodel.jsonc"
if "$CHECK" "$CHECKER" "$ROOT/badmodel.jsonc" "$SCHEMA" > "$ROOT/out2" 2>&1; then
  fail "an invalid model reference passed schema validation"
fi
printf '{"providers":{"p":{"settings":{"apiKey":"x"}}}}\n' > "$ROOT/key.jsonc"
if "$CHECK" "$CHECKER" "$ROOT/key.jsonc" "$SCHEMA" > "$ROOT/out3" 2>&1; then
  fail "a config API key passed validation"
fi
grep -q 'secrets must not live in config' "$ROOT/out3" || fail "the secret-in-config rule was not enforced"
ok "invalid JSONC, invalid models and inline keys are refused offline"

echo "== the admin allowlist and cross-field checks"
jq '.providers.deepseek.models.flash.limit = {context: 128000, output: 8192}' "$SRC" > "$SRC.tmp"
mv "$SRC.tmp" "$SRC"
"$CLI" config validate >/dev/null || fail "a valid limit was rejected"
cp "$SRC" "$ROOT/keep.json"
jq '.extensions.opencode.models.default = "deepseek/not-defined"' "$SRC" > "$SRC.tmp"
mv "$SRC.tmp" "$SRC"
if "$CLI" config validate > "$ROOT/badmodel.log" 2>&1; then fail "a model missing from its provider block was accepted"; fi
grep -q 'extensions.opencode.models.default' "$ROOT/badmodel.log" || fail "the bad model path was not named"
jq '.extensions.opencode.models.default = "not-a-reference"' "$ROOT/keep.json" > "$SRC"
if "$CLI" config validate > "$ROOT/badmodel2.log" 2>&1; then fail "a malformed model was accepted"; fi
grep -q 'extensions.opencode.models.default.*provider/model' "$ROOT/badmodel2.log" || fail "the malformed model was not explained"
jq '.extensions.opencode.models.default = "catalog-provider/vendor/some-model"' "$ROOT/keep.json" > "$SRC"
"$CLI" config validate >/dev/null || fail "a catalog provider with a slash in its model id was rejected"
jq 'del(.extensions.opencode.models.default, .extensions.opencode.models.small)' "$ROOT/keep.json" > "$SRC"
"$CLI" config validate >/dev/null || fail "a config with no model was rejected"
cp "$ROOT/keep.json" "$SRC"
"$CLI" config validate >/dev/null || fail "the repaired config is invalid"
ok "models are checked by JSON path where the file can know them, and a catalog provider needs no block"

echo "== roles, provider env and model cost are validated by JSON path"
cp "$SRC" "$ROOT/good2.json"
bad() {
  jq "$1" "$ROOT/good2.json" > "$ROOT/cand.json"
  if "$CLI" config validate --file "$ROOT/cand.json" > "$ROOT/cand.log" 2>&1; then
    fail "$3 was accepted"
  fi
  grep -q "$2" "$ROOT/cand.log" || { cat "$ROOT/cand.log" >&2; fail "$3: the path $2 was not named"; }
}
good() {
  jq "$1" "$ROOT/good2.json" > "$ROOT/cand.json"
  "$CLI" config validate --file "$ROOT/cand.json" > "$ROOT/cand.log" 2>&1 \
    || { cat "$ROOT/cand.log" >&2; fail "$2 was rejected"; }
}
good '.extensions.opencode.models.roles = {lead: "deepseek/deepseek-flash", builder: "deepseek/flash", reviewer: "deepseek/flash"}' "valid roles (by model id and by key)"
bad '.extensions.opencode.models.roles = {judge: "deepseek/deepseek-flash"}' 'extensions.opencode.models.roles.judge' "an unknown role"
bad '.extensions.opencode.models.roles = {builder: "deepseek/missing"}' 'extensions.opencode.models.roles.builder' "a role with an undefined model"
good '.extensions.opencode.models.roles = {builder: "nope/vendor/deepseek-flash"}' "a role on a provider with no block (a catalog provider)"
bad '.extensions.opencode.models.roles = {builder: "flash"}' 'extensions.opencode.models.roles.builder' "a role that is not provider/model"
bad '.extensions.opencode.models.roles = "x"' 'extensions.opencode.models.roles' "a non-object roles"
good '.providers.other = {settings: {baseURL: "https://x.test"}, models: {m: {modelID: "m"}}}
     | .extensions.opencode.models.roles = {builder: "other/m"}' "a role on a second provider"
good '.providers.deepseek.env = ["DEEPSEEK_API_KEY", "MY_KEY_2"]' "valid provider env names"
bad '.providers.deepseek.env = ["bad name"]' 'providers.deepseek.env' "an env name with a space"
bad '.providers.deepseek.env = ["lower"]' 'providers.deepseek.env' "a lowercase env name"
bad '.providers.deepseek.env = "DEEPSEEK_API_KEY"' 'providers.deepseek.env' "a string env"
good '.providers.deepseek.models.flash.cost = {input: 0.1, output: 0.4, cache: {read: 0.01, write: 0.1}}' "a valid model cost"
bad '.providers.deepseek.models.flash.cost = {input: 1}' 'cost.output' "a cost without output"
bad '.providers.deepseek.models.flash.cost = {input: -1, output: 1}' 'cost.input' "a negative cost"
bad '.providers.deepseek.models.flash.cost = {input: 1, output: 1, cache: {read: -2}}' 'cost.cache.read' "a negative cache cost"
bad '.providers.deepseek.models.flash.cost = {input: 1, output: 1, tier: 1}' 'cost.tier' "an unsupported cost key"
bad '.providers.deepseek.models.flash.cost = 3' 'models.flash.cost' "a numeric cost"
ok "roles, env and cost are checked, malformed ones by path"

echo "== roles render per-agent models; the provider env names reach the wrapper"
PENV="$ROOT/etc/abox/provider-env"
rendered() {
  node -e '
    const fs=require("fs"); const {parse}=require(process.argv[1]);
    process.stdout.write(JSON.stringify(parse(fs.readFileSync(process.argv[2],"utf8"),[],{allowTrailingComma:true})));
  ' "$REPO/runner/node_modules/jsonc-parser" "$CFG"
}
cp "$SRC" "$ROOT/good3.json"
"$CLI" config sync --yes >/dev/null || fail "config sync failed"
compact=$(rendered)
jq -e '.agents.builder.model == "deepseek/deepseek-flash" and .agents.reviewer.model == "deepseek/deepseek-flash"
       and .agents.title.model == "deepseek/deepseek-flash"' <<<"$compact" >/dev/null \
  || fail "builder/reviewer were not pinned to the default model"
"$CHECK" "$CHECKER" "$CFG" "$SCHEMA" >/dev/null || fail "the rendered agents failed schema validation"
[[ "$(cat "$PENV")" == "DEEPSEEK_API_KEY provider_deepseek" ]] \
  || fail "provider-env is not the seeded provider's variable and the credential that holds its key: $(cat "$PENV")"
[[ "$(stat -c %a "$PENV")" == "444" ]] || fail "provider-env is not 0444"
ok "no roles: every agent runs on opencode.model and provider-env maps the seeded variable to its credential"

jq '.providers.deepseek.models.pro = {modelID: "deepseek-pro"}
    | .extensions.opencode.models.roles = {reviewer: "deepseek/deepseek-pro", lead: "deepseek/deepseek-pro"}' \
  "$ROOT/good3.json" > "$SRC"
"$CLI" config sync --yes >/dev/null || fail "config sync with roles failed"
compact=$(rendered)
jq -e '.agents.reviewer.model == "deepseek/deepseek-pro" and .agents.builder.model == "deepseek/deepseek-flash"' \
  <<<"$compact" >/dev/null || fail "roles.reviewer / the unset builder were not rendered as configured"
if jq -e '.agents | has("triage") or has("lead")' <<<"$compact" >/dev/null; then
  fail "triage and lead sessions get their model from the runner, not from agents.*"
fi
"$CHECK" "$CHECKER" "$CFG" "$SCHEMA" >/dev/null || fail "the rendered roles failed schema validation"
ok "builder and reviewer models are rendered per role and validate against the pinned schema"

jq '.providers.deepseek.models.pro = {modelID: "deepseek-pro"}
    | .extensions.opencode.models.default = "deepseek/deepseek-flash#max"
    | .extensions.opencode.models.roles = {reviewer: "deepseek/deepseek-pro#high"}' "$ROOT/good3.json" > "$SRC"
"$CLI" config sync --yes >/dev/null || fail "config sync with variants failed"
compact=$(rendered)
jq -e '.model == "deepseek/deepseek-flash" and .agents.title.model == "deepseek/deepseek-flash"
       and .agents.builder.model == "deepseek/deepseek-flash#max" and .agents.reviewer.model == "deepseek/deepseek-pro#high"
       and ([.agents[] | has("variant")] | any | not)' <<<"$compact" >/dev/null \
  || fail "the variants were not rendered as planned: $(jq -c '{model, agents}' <<<"$compact")"
"$CHECK" "$CHECKER" "$CFG" "$SCHEMA" >/dev/null || fail "the rendered variants failed schema validation"
jq '.extensions.opencode.models.small = "deepseek/deepseek-flash#low"' "$SRC" > "$ROOT/variant-small.json" && cat "$ROOT/variant-small.json" > "$SRC"
"$CLI" config sync --yes >/dev/null || fail "config sync with a small model's variant failed"
jq -e '.agents.title.model == "deepseek/deepseek-flash#low"' <<<"$(rendered)" >/dev/null || fail "the small model's variant was not kept for titles"
"$CHECK" "$CHECKER" "$CFG" "$SCHEMA" >/dev/null || fail "the small model's variant failed schema validation"
cp "$ROOT/good3.json" "$SRC"
ok "variants: the root and the title without the default's, builder/reviewer and a small model with theirs, schema-valid"

jq '.providers.other = {env: ["OTHER_API_KEY"], settings: {baseURL: "https://other.test/v1"},
                                  models: {m: {modelID: "m-1"}}}
    | .providers.deepseek.env = ["DEEPSEEK_API_KEY"]
    | .extensions.opencode.models.default = "other/m-1" | .extensions.opencode.models.small = "other/m-1"
    | .providers.other.env = ["OTHER_API_KEY", "OTHER_ALIAS_KEY"]' \
  "$ROOT/good3.json" > "$SRC"
"$CLI" config sync --yes >/dev/null || fail "config sync with a second provider failed"
[[ ! -s "$PENV" ]] || fail "a provider with no sealed key must not be exported: $(cat "$PENV")"
printf 'provider_other=fake-other-key\n' > "$ROOT/other.env"
"$CLI" provider login other --secret-file "$ROOT/other.env" >/dev/null 2>&1 || fail "provider login other failed"
[[ "$(cat "$PENV")" == $'OTHER_API_KEY provider_other\nOTHER_ALIAS_KEY provider_other' ]] \
  || fail "provider-env is not the default model's provider variables: $(cat "$PENV")"
cp "$ROOT/good3.json" "$SRC"
"$CLI" config sync --yes >/dev/null || fail "restoring the seeded config failed"
[[ "$(cat "$PENV")" == "DEEPSEEK_API_KEY provider_deepseek" ]] || fail "the unused provider is still exported: $(cat "$PENV")"
ok "provider-env lists only referenced providers that have a sealed key"

echo "== a provider's variable names are optional (the catalog gives them); reserved names are refused"
cp "$SRC" "$ROOT/good2.json"
good '.providers.other = {settings: {baseURL: "https://other.test/v1"}, models: {m: {modelID: "m-1"}}}
      | .extensions.opencode.models.default = "other/m-1" | .extensions.opencode.models.small = "other/m-1"' "a default provider block without env (the catalog or the admin names it)"
good '.providers.other = {env: ["OTHER_API_KEY"], settings: {baseURL: "https://other.test/v1"}, models: {m: {modelID: "m-1"}}}
      | .extensions.opencode.models.default = "other/m-1" | .extensions.opencode.models.small = "other/m-1"' "a non-seeded default provider with env"
good '.providers.unused = {settings: {baseURL: "https://x.test"}, models: {m: {modelID: "m"}}}' \
  "an unused provider without env"
good 'del(.providers.deepseek.env)' "the seeded provider without env (the wrapper falls back)"
for name in PATH HOME LD_PRELOAD OPENCODE_SERVER_PASSWORD OPENCODE_CONFIG_DIR ABOX_TREE CREDENTIALS_DIRECTORY NODE_OPTIONS \
  OPENCODE_API_KEY ANTHROPIC_BASE_URL CLAUDE_CONFIG_DIR; do
  bad ".providers.deepseek.env = [\"$name\"]" 'providers.deepseek.env' "the reserved name $name"
done
# a harness's env prefix is reserved but for the provider's own key variable
good '.providers.deepseek.env = ["DEEPSEEK_API_KEY"]' "a provider's own key variable"
ok "env is optional and reserved names are refused"

echo "== repos add/remove edit only the admin source"
# repos add asks GitHub on the repo host's socket in /run/abox-svc: the github extension's service
# shellcheck source=lib/github-server.sh
. "$REPO/tests/lib/github-server.sh"
github_server_start || fail "the github extension's service did not start"
"$CLI" repos add o/r --yes >/dev/null || fail "repos add failed"
jq -e '.repos[] | select(.slug == "o/r") | .base == "main" and .timeout_min == 60 and .enabled' "$SRC" >/dev/null \
  || fail "repos add did not write the defaults"
"$CLI" config validate >/dev/null || fail "config validate failed"
out=$("$CLI" repos list)
grep -q 'o/r' <<<"$out" || fail "repos list did not show the repo"
if "$CLI" repos add not-a-slug >/dev/null 2>&1; then fail "an invalid slug was accepted"; fi
"$CLI" repos remove o/r --yes >/dev/null || fail "repos remove failed"
jq -e '.repos == []' "$SRC" >/dev/null || fail "repos remove did not remove the repo"
ok "repos add/list/remove and config validate work unprivileged"

echo "== config sync --dry-run changes nothing"
before=$(sha256sum "$ROOT/etc/abox/config.json" | cut -d' ' -f1)
out=$("$CLI" config sync --dry-run)
[[ "$before" == "$(sha256sum "$ROOT/etc/abox/config.json" | cut -d' ' -f1)" ]] \
  || fail "a dry run changed the deployed config"
grep -q 'dry run' <<<"$out" || fail "the dry run did not say so"
"$CLI" config sync --yes >/dev/null || fail "config sync failed"
ok "dry run is read-only and a real apply deploys"

echo "== the server wrapper tolerates a read-only credential directory"
# systemd mounts /run/credentials/<unit> read-only, so any unlink in the wrapper fails with EROFS and, under `set -e`,
# takes the server down in a restart loop.
creds="$ROOT/creds-ro"
mkdir -p "$creds"
printf 'fake-server-password\n' > "$creds/opencode_server_password"
printf 'fake-model-key\n' > "$creds/llm_api_key"
chmod 0500 "$creds"
ocstub="$ROOT/opencode-stub"
cat > "$ocstub" <<'EOF'
#!/bin/sh
printf 'stub:%s\n' "$*"
EOF
chmod 0755 "$ocstub"
out=$(CREDENTIALS_DIRECTORY="$creds" OPENCODE_BIN="$ocstub" ABOX_HARNESS_PORT=49380 \
      "$REPO/extensions/opencode/bin/opencode-server-wrapper") \
  || fail "the wrapper failed on a read-only credential directory"
grep -q 'stub:serve --hostname 127.0.0.1 --port 49380' <<<"$out" \
  || fail "the wrapper did not exec the server"
if grep -q 'fake-server-password\|fake-model-key' <<<"$out"; then
  fail "the wrapper leaked a credential"
fi
chmod 0700 "$creds"
ok "a read-only credential directory does not kill the server"

echo "== the wrapper exports each sealed key under its provider's variable names and no other"
printf 'fake-key-one\n' > "$creds/provider_one"
printf 'fake-key-two\n' > "$creds/provider_two-cn"
keystub="$ROOT/opencode-keystub"
cat > "$keystub" <<'EOF'
#!/bin/sh
for n in DEEPSEEK_API_KEY OTHER_API_KEY OTHER_ALIAS_KEY ONE_KEY TWO_KEY; do
  eval "v=\${$n-}"
  case "$v" in
    fake-model-key) echo "llm_api_key:$n" ;;
    fake-key-one) echo "one:$n" ;;
    fake-key-two) echo "two:$n" ;;
    '') ;;
    *) echo "other:$n" ;;
  esac
done
EOF
chmod 0755 "$keystub"
run_wrapper() {
  env -u DEEPSEEK_API_KEY -u OTHER_API_KEY -u OTHER_ALIAS_KEY -u ONE_KEY -u TWO_KEY \
    CREDENTIALS_DIRECTORY="$creds" OPENCODE_BIN="$keystub" ABOX_PROVIDER_ENV="$1" \
    "$REPO/extensions/opencode/bin/opencode-server-wrapper"
}
printf 'ONE_KEY provider_one\nTWO_KEY provider_two-cn\nDEEPSEEK_API_KEY\n' > "$ROOT/penv-map"
out=$(run_wrapper "$ROOT/penv-map") || fail "the wrapper failed with a credential map"
[[ "$out" == $'one:ONE_KEY\ntwo:TWO_KEY' ]] \
  || fail "each key must go to its own variable: $out"
ok "two providers: each sealed key reaches only its own variable; a one-token line (no credential) is never read"

printf 'ONE_KEY provider_one\nTWO_KEY provider_missing\n' > "$ROOT/penv-missing"
out=$(run_wrapper "$ROOT/penv-missing" 2> "$ROOT/penv-missing.err") || fail "a missing credential must not take the server down"
[[ "$out" == "one:ONE_KEY" ]] || fail "the key that exists was lost, or the missing one invented: $out"
grep -q 'no sealed key for TWO_KEY (provider_missing)' "$ROOT/penv-missing.err" || fail "the missing key was not reported"
ok "a provider whose key is not sealed is skipped with a note; the server stays up"

# provider_sub/../provider_two-cn resolves to a real credential through a directory: only the character check stops it.
mkdir "$creds/provider_sub"
printf 'ONE_KEY ../provider_one\nTWO_KEY github_token\nTWO_KEY provider_ONE\nONE_KEY provider_one extra\nTWO_KEY provider_sub/../provider_two-cn\n' > "$ROOT/penv-evil"
run_wrapper "$ROOT/penv-evil" > "$ROOT/penv-evil.out" 2> "$ROOT/penv-evil.err" && fail "a map naming no valid credential must fail closed"
[[ ! -s "$ROOT/penv-evil.out" ]] || fail "something was exported from an invalid map: $(cat "$ROOT/penv-evil.out")"
rmdir "$creds/provider_sub"
ok "a credential name outside provider_<id> (a path, a traversal, the GitHub token, upper case, a third token) is never read"

out=$(run_wrapper "$ROOT/penv-does-not-exist") || fail "the wrapper failed without a provider-env file"
[[ -z "$out" ]] || fail "an absent provider-env must export nothing (no provider is assumed): $out"
: > "$ROOT/penv-empty"
out=$(run_wrapper "$ROOT/penv-empty") || fail "the wrapper failed with an empty provider-env file"
[[ -z "$out" ]] || fail "an empty provider-env must export nothing: $out"
ok "no map, no key exported: the wrapper names no provider"

printf 'bad name\nlower_case\n9LEADING\n' > "$ROOT/penv-bad"
if run_wrapper "$ROOT/penv-bad" > "$ROOT/penv-bad.out" 2> "$ROOT/penv-bad.err"; then
  fail "the wrapper started with a provider-env that names no valid variable"
fi
grep -q 'names no valid variable' "$ROOT/penv-bad.err" || fail "the refusal was not explained"
if grep -q 'llm_api_key:\|one:\|two:' "$ROOT/penv-bad.out"; then fail "a key was exported despite an invalid provider-env"; fi
printf 'ONE_KEY provider_one\nbad name\n' > "$ROOT/penv-mixed"
out=$(run_wrapper "$ROOT/penv-mixed") || fail "a valid name next to an invalid one was refused"
[[ "$out" == "one:ONE_KEY" ]] || fail "an invalid name was exported or the valid one lost: $out"
ok "invalid names are never exported, and a file with none fails closed"

echo "opencode/config tests passed"
