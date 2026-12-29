package ops

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/syncstate"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `abox config sync`: config.state reads the deployed set and the last sync's record; config.write writes the admin's
// copies (each replaced one kept first), applies, and records the deployed set as the last sync's.
func init() {
	register(
		&Op{Name: "config.state", Root: true, Timeout: time.Minute, AnswerMax: 64 << 20, Decode: strict[ConfigStateArgs],
			Run: typed(configState)},
		&Op{Name: "config.write", Write: true, Root: true, Sensitive: true, Timeout: configTimeout, Decode: strict[ConfigWriteArgs],
			Run: typed(configWrite), AuditArgs: configWriteAudit},
	)
}

// ConfigStateArgs: Files asks the files' contents too (a client's sync pulls them).
type ConfigStateArgs struct {
	Files bool `json:"files"`
}

// ConfigSyncState: the deployed set; Synced, the last sync's record; Changed, the files changed on the box since.
type ConfigSyncState struct {
	AdminDir string             `json:"admin_dir,omitempty"`
	Digest   string             `json:"digest"`
	Files    syncstate.Manifest `json:"files"`
	Content  map[string][]byte  `json:"content,omitempty"`
	Synced   syncstate.Manifest `json:"synced"`
	Changed  []string           `json:"changed"`
	// with Files: the last sync's config.json (the merge's base) and the admin's tree on the box
	SyncedConfig []byte             `json:"synced_config,omitempty"`
	AdminFiles   syncstate.Manifest `json:"admin_files,omitempty"`
	AdminContent map[string][]byte  `json:"admin_content,omitempty"`
}

// ConfigWriteArgs: Put and Remove change the admin's copies (config.json is never removed); Digest is the planned
// state's. Every write applies the configuration.
type ConfigWriteArgs struct {
	Digest string            `json:"digest"`
	Put    map[string][]byte `json:"put"`
	Remove []string          `json:"remove"`
}

type ConfigWritten struct {
	Backup    string   `json:"backup,omitempty"`
	Written   []string `json:"written"`
	Removed   []string `json:"removed"`
	Applied   bool     `json:"applied"`
	Restarted []string `json:"restarted"`
	Reloaded  []string `json:"reloaded,omitempty"`
	// ExtensionsFailed: the extensions whose change failed while the core applied the configuration
	ExtensionsFailed []string `json:"extensions_failed,omitempty"`
}

func ConfigSyncStateOf(fsys sys.FS, p box.Paths, files bool) (*ConfigSyncState, error) {
	dir := apply.AdminDirOf(fsys, p)
	m, content, err := configsync.BoxTree(p, dir).Read(fsys, files)
	if err != nil {
		return nil, err
	}
	out := &ConfigSyncState{AdminDir: dir, Digest: m.Digest(), Files: m, Content: content, Changed: []string{}}
	if _, err := fsys.Stat(configsync.BoxStateFile(p)); err == nil {
		synced, err := syncstate.Load(fsys, configsync.BoxStateFile(p))
		if err != nil {
			return nil, err
		}
		out.Synced = synced
		if files {
			if data, err := fsys.ReadFileLimit(configsync.BoxBaseFile(p), configsync.MaxFile); err == nil && syncstate.Hash(data) == synced[configsync.KeyConfig] {
				out.SyncedConfig = data
			}
		}
		out.Changed = configsync.Changed(synced, m)
		if out.Changed == nil {
			out.Changed = []string{}
		}
	}
	return out, nil
}

func configState(ctx context.Context, d Deps, args ConfigStateArgs) (*ConfigSyncState, error) {
	st, err := ConfigSyncStateOf(d.S.FS, d.P, args.Files)
	if err != nil {
		return nil, failed(err)
	}
	if !args.Files {
		return st, nil
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	if info, err := d.S.FS.Lstat(filepath.Join(a.Home, ".abox")); err != nil || !info.IsDir() {
		// no admin tree to compare (or not a folder: never followed)
		return st, nil
	}
	mine, content, err := configsync.HomeTree(a.Home, st.AdminDir).Read(d.S.FS, true)
	if err != nil {
		return nil, failed(err)
	}
	st.AdminFiles, st.AdminContent = mine, map[string][]byte{}
	for k, h := range mine {
		if st.Files[k] != h {
			st.AdminContent[k] = content[k]
		}
	}
	return st, nil
}

func configWrite(ctx context.Context, d Deps, args ConfigWriteArgs) (*ConfigWritten, error) {
	dir := apply.AdminDirOf(d.S.FS, d.P)
	deployed := configsync.BoxTree(d.P, dir)
	keys := map[string]bool{}
	for k := range args.Put {
		if err := deployed.CheckKey(k); err != nil {
			return nil, BadRequest("%v", err)
		}
		keys[k] = true
	}
	for _, k := range args.Remove {
		if err := deployed.CheckKey(k); err != nil {
			return nil, BadRequest("%v", err)
		}
		if k == configsync.KeyConfig {
			return nil, Refused("a sync cannot remove config.json, because the box needs one")
		}
		if keys[k] {
			return nil, BadRequest("%s is named twice", k)
		}
		keys[k] = true
	}
	a, err := adminOf(ctx, d)
	if err != nil {
		return nil, err
	}
	held, release, err := holdAndLock(ctx, d, a)
	if err != nil {
		return nil, err
	}
	defer release()
	st, err := ConfigSyncStateOf(d.S.FS, d.P, false)
	if err != nil {
		return nil, failed(err)
	}
	if args.Digest != "" && args.Digest != st.Digest {
		return nil, Conflict("the box's configuration changed since it was read. Run the command again")
	}
	res := &ConfigWritten{Written: []string{}, Removed: []string{}, Restarted: []string{}}
	home := configsync.HomeTree(a.Home, dir)
	// what it replaces, kept first
	before := map[string][]byte{}
	to := filepath.Join(box.BackupsDir(d.P), "config-"+syncstate.Stamp(d.S.Now()))
	sorted := slices.Sorted(maps.Keys(keys))
	for _, k := range sorted {
		mine, _ := home.Path(k)
		dep, _ := deployed.Path(k)
		data, kept, err := held.Keep(mine)
		if err != nil {
			return nil, failed(err)
		}
		if kept {
			res.Backup = to
			before[k] = data
			if err := syncstate.KeepData(d.S.FS, data, filepath.Join(to, "admin", filepath.FromSlash(k))); err != nil {
				return nil, failed(err)
			}
		}
		if kept, err = syncstate.KeepFile(d.S.FS, dep, filepath.Join(to, "box", filepath.FromSlash(k))); err != nil {
			return nil, failed(err)
		} else if kept {
			res.Backup = to
		}
	}
	undo := func() {
		for _, k := range sorted {
			mine, _ := home.Path(k)
			if data, ok := before[k]; ok {
				_ = held.Write(mine, data, modeOf(k))
			} else {
				_ = held.Remove(mine)
			}
		}
	}
	for _, k := range sorted {
		mine, _ := home.Path(k)
		if data, ok := args.Put[k]; ok {
			if err := held.Write(mine, data, modeOf(k)); err != nil {
				undo()
				return nil, failed(err)
			}
			res.Written = append(res.Written, k)
			continue
		}
		if err := held.Remove(mine); err != nil {
			undo()
			return nil, failed(err)
		}
		res.Removed = append(res.Removed, k)
	}
	b, source, err := planBox(ctx, d)
	if err != nil {
		undo()
		return nil, err
	}
	run := d.Apply
	if run == nil {
		run = engine.ApplyLocked
	}
	err = run(ctx, b, source)
	res.Restarted = append(res.Restarted, b.Restarted...)
	res.Reloaded = b.Reloaded
	res.ExtensionsFailed = apply.FailedIDs(err)
	if err != nil {
		if !b.Started {
			undo()
			if errors.Is(err, apply.ErrStale) {
				return nil, Conflict("%v", err)
			}
		}
		return res, &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
	}
	res.Applied = true
	return res, recordSync(d)
}

func recordSync(d Deps) error {
	m, _, err := configsync.BoxTree(d.P, apply.AdminDirOf(d.S.FS, d.P)).Read(d.S.FS, false)
	if err != nil {
		return failed(err)
	}
	if err := syncstate.Save(d.S.FS, configsync.BoxStateFile(d.P), m); err != nil {
		return failed(err)
	}
	data, err := d.S.FS.ReadFileLimit(d.P.ConfigDeployed, configsync.MaxFile)
	if err != nil {
		return failed(err)
	}
	if err := d.S.FS.WriteFile(configsync.BoxBaseFile(d.P), data, 0o600); err != nil {
		return failed(err)
	}
	return nil
}

func modeOf(key string) fs.FileMode {
	if key == configsync.KeyConfig {
		return 0o600
	}
	return 0o644
}

// configWriteAudit: the files' names (each a key config sync keeps), never their contents.
func configWriteAudit(args any) map[string]any {
	a, ok := args.(ConfigWriteArgs)
	if !ok {
		return nil
	}
	var put, removed []string
	for k := range a.Put {
		if configsync.CleanKey(k) {
			put = append(put, k)
		}
	}
	for _, k := range a.Remove {
		if configsync.CleanKey(k) {
			removed = append(removed, k)
		}
	}
	slices.Sort(put)
	slices.Sort(removed)
	return map[string]any{"put": strings.Join(put, ","), "remove": strings.Join(removed, ",")}
}

// holdAndLock holds the admin's file (holdAdminFile), then takes the apply lock; release lets go of the lock, then the
// file.
func holdAndLock(ctx context.Context, d Deps, a sys.Admin) (*adminfiles.Held, func(), error) {
	held, err := holdAdminFile(ctx, d, a)
	if err != nil {
		return nil, nil, err
	}
	lock, err := sys.AcquireApplyLock(ctx, d.P.Etc, d.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		held.Release()
		return nil, nil, Conflict("%v", err)
	}
	return held, func() { lock.Release(); held.Release() }, nil
}
