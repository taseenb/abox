package config

import (
	"bytes"
	"slices"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/syncstate"
)

// boxSideOf: from a client the box's side is its admin's tree (what its next apply deploys), so an unapplied box change
// settles in one sync; on the box the admin's tree is this side.
func boxSideOf(st *ops.ConfigSyncState, onBox bool) {
	if onBox || st.AdminFiles == nil {
		return
	}
	for k := range st.Content {
		if _, ok := st.AdminFiles[k]; !ok {
			delete(st.Content, k)
		}
	}
	for k, data := range st.AdminContent {
		if st.Content == nil {
			st.Content = map[string][]byte{}
		}
		st.Content[k] = data
	}
	st.Files = st.AdminFiles
}

// baseConfigOf: the last sync's config.json, when kept and matching the record's hash (else nil: no per-key merge).
func baseConfigOf(e *cli.Env, st *ops.ConfigSyncState, base syncstate.Manifest, home, boxName string, onBox bool) []byte {
	data := st.SyncedConfig
	if !onBox {
		data, _ = e.FS.ReadFileLimit(configsync.ClientBaseFile(home, boxName), configsync.MaxFile)
	}
	if data == nil || syncstate.Hash(data) != base[configsync.KeyConfig] {
		return nil
	}
	return data
}

// mergeConfig merges config.json per key when no key changed differently on both sides; the result goes both ways
// instead of a conflict. Else it returns the keys changed on both.
func mergeConfig(plan *syncstate.Plan, baseData []byte, mine syncstate.Manifest, mineFiles map[string][]byte, st *ops.ConfigSyncState) (merged bool, keys []string) {
	k := configsync.KeyConfig
	at := slices.Index(plan.Conflicts, k)
	if at < 0 || baseData == nil || mineFiles[k] == nil || st.Content[k] == nil {
		return false, nil
	}
	data, conflicts, ok := configsync.MergeConfig(baseData, mineFiles[k], st.Content[k])
	if !ok || len(conflicts) > 0 {
		return false, conflicts
	}
	plan.Conflicts = slices.Delete(plan.Conflicts, at, at+1)
	plan.Push, plan.Pull = append(plan.Push, k), append(plan.Pull, k)
	h := syncstate.Hash(data)
	mineFiles[k], mine[k] = data, h
	st.Content[k], st.Files[k] = data, h
	return true, nil
}

// keepLayout: a config.json brought here (and not merged) becomes the admin's file edited to the box's value
// (configsync.Edited), so the admin's layout and key order survive. When that edit is the admin's file as it is (the box's
// copy differs in its layout only), it is sent to the box instead; when it is neither side's bytes, it goes both ways, as
// a merge does (the two sides keep one hash).
func keepLayout(p *syncstate.Plan, mine syncstate.Manifest, mineFiles map[string][]byte, st *ops.ConfigSyncState) {
	k := configsync.KeyConfig
	if !slices.Contains(p.Pull, k) || slices.Contains(p.Push, k) || mineFiles[k] == nil || st.Content[k] == nil {
		return
	}
	kept, ok := configsync.Edited(mineFiles[k], st.Content[k])
	switch {
	case !ok || bytes.Equal(kept, st.Content[k]):
		return
	case bytes.Equal(kept, mineFiles[k]):
		p.Pull = slices.DeleteFunc(p.Pull, func(key string) bool { return key == k })
		p.Push = append(p.Push, k)
		return
	}
	h := syncstate.Hash(kept)
	p.Push = append(p.Push, k)
	mineFiles[k], mine[k] = kept, h
	st.Content[k], st.Files[k] = kept, h
}

// saveBaseConfig keeps this machine's copy of config.json (the next merge's base).
func saveBaseConfig(e *cli.Env, home, boxName string, next syncstate.Manifest, mineFiles map[string][]byte, st *ops.ConfigSyncState) error {
	h := next[configsync.KeyConfig]
	for _, data := range [][]byte{mineFiles[configsync.KeyConfig], st.Content[configsync.KeyConfig]} {
		if data != nil && syncstate.Hash(data) == h {
			return e.FS.WriteFile(configsync.ClientBaseFile(home, boxName), data, 0o600)
		}
	}
	return nil
}
