# shellcheck shell=bash
# tests/release-tree.sh: sourced (bash). release_tree DIR copies this checkout to DIR as a test world's release tree:
# node_modules linked, the test build copied with its time (the staleness check), every OpenCode plugin pinned to
# tests/fixtures/opencode-plugin.tgz (no network). Memory's hooks need root and Docker: the systemd-run stub records,
# never runs them (SYSTEMD_RUN_FAKE). A recorder maps DIR back to <REPO>.
release_tree() {
  local dir=$1 sum m old
  export SYSTEMD_RUN_FAKE='/extensions/hindsight/(hooks|bin)/'
  mkdir -p "$dir/dist"
  rsync -a --exclude .git --exclude node_modules --exclude .claude --exclude .DS_Store --exclude /dist --exclude /tmp --exclude /site \
    "$REPO/" "$dir/"
  ln -s "$REPO/runner/node_modules" "$dir/runner/node_modules"
  cp -p "$REPO/dist/abox-testhooks_$(tr -d '[:space:]' < "$REPO/VERSION")_linux_"* "$dir/dist/"
  sum=$(sha256sum "$REPO/tests/fixtures/opencode-plugin.tgz" | cut -d' ' -f1)
  for m in "$dir"/extensions/*/extension.json; do
    for old in $(jq -r '.harness.opencode.plugins[]?.sha256' "$m"); do
      sed -i "s/$old/$sum/" "$m"
    done
  done
}
