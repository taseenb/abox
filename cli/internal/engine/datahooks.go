package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/buildinfo"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// DataHookTimeout bounds a backup or restore hook (a sandboxed one's RuntimeMaxSec= too).
const DataHookTimeout = time.Duration(ext.SandboxRuntimeMax) * time.Second

// The data hooks' runner, shared by abox backup, ext backup, a removal's final backup, the upgrade's snapshot and
// restores.

// BackupData runs m's backup hook into dest, a new root-only folder below one only root enters. false: nothing backed up
// (folder empty, e.g. service stopped); the folder is removed.
func (e *Extensions) BackupData(m *ext.Manifest, dest string) (bool, error) {
	if err := e.S.FS.EnsureDir(dest, 0o700); err != nil {
		return false, err
	}
	agents := len(m.HomeDataDirs()) > 0
	if agents {
		if err := e.lendDump(dest); err != nil {
			return false, err
		}
	}
	err := e.hook(m, ext.HookBackup, e.dataOptions(m.ID), dest)
	if agents {
		if terr := e.takeDump(dest); err == nil && terr != nil {
			err = fmt.Errorf("hook %s: %w", m.HookPath(ext.HookBackup), terr)
		}
	}
	if err != nil {
		return false, err
	}
	if !e.emptyDir(dest) {
		return true, nil
	}
	return false, e.S.FS.Remove(dest)
}

// RestoreData runs m's restore hook with src, which it leaves as it is. false: nothing to restore. m's own units are
// stopped around the hook, which replaces the data they hold open. Those that were not stopped before start again, also
// when it fails or a signal ends it.
func (e *Extensions) RestoreData(m *ext.Manifest, src string) (_ bool, err error) {
	if e.emptyDir(src) {
		return false, nil
	}
	if len(m.HomeDataDirs()) > 0 {
		lent, done, err := e.lendCopy(src)
		if err != nil {
			return false, fmt.Errorf("%s's data was not restored: %w", m.ID, err)
		}
		defer done()
		src = lent
	}
	var starts []func() error
	defer func() {
		for _, start := range starts {
			if serr := start(); serr != nil && err == nil {
				err = serr
			}
		}
	}()
	up := e.pastStop()
	units, agents := socketsFirst(m), m.AgentsServiceUnits()
	stopped := map[string]bool{} // asked before the first stop: a stopped socket or unit may take another with it
	for _, u := range units {
		stopped[u] = sys.UnitProps(e.Ctx, e.S.Runner, u, "ActiveState")["ActiveState"] == "inactive"
	}
	for _, u := range agents {
		stopped[u] = e.agentsUnitStopped(u)
	}
	for _, u := range units {
		serr := sys.Systemctl(e.Ctx, e.S.Runner, "stop", u)
		if errors.Is(serr, sys.ErrUnitAbsent) {
			continue
		}
		if !stopped[u] {
			starts = append(starts, func() error { return sys.Systemctl(up.Ctx, up.S.Runner, "start", u) })
		}
		if serr != nil {
			return false, fmt.Errorf("%w: %s's data was not restored", serr, m.ID)
		}
	}
	for _, u := range agents {
		if !stopped[u] {
			starts = append(starts, func() error {
				if !up.asAgents("start", u) {
					return fmt.Errorf("could not start the agents' %s", u)
				}
				return nil
			})
		}
		if !e.asAgents("stop", u) {
			return false, fmt.Errorf("could not stop the agents' %s: %s's data was not restored", u, m.ID)
		}
	}
	return true, e.hook(m, ext.HookRestore, e.dataOptions(m.ID), src)
}

// pastStop is e for what must still run after a signal: neither the context's end nor StopAfter refuses its commands.
func (e *Extensions) pastStop() *Extensions {
	up := *e
	up.Ctx, up.S.Runner = context.WithoutCancel(e.Ctx), sys.PastStop(e.S.Runner)
	if e.B != nil {
		b := *e.B
		b.Ctx, b.S.Runner = up.Ctx, sys.PastStop(b.S.Runner)
		up.B = &b
	}
	return &up
}

// agentsUnitStopped: the agents' unit is down, and did not fail; false when their manager does not answer.
func (e *Extensions) agentsUnitStopped(unit string) bool {
	var out bytes.Buffer
	res, err := e.B.AsAgents(&out, io.Discard, "systemctl", "--user", "show", "-p", "ActiveState", unit)
	return err == nil && res.OK() && strings.TrimSpace(out.String()+string(res.Stdout)) == "ActiveState=inactive"
}

// ExtensionArchive backs up m's data into PREFIX-STAMP.tar.gz in dir (root's) and returns its path, "" when empty.
func (e *Extensions) ExtensionArchive(m *ext.Manifest, dir, prefix string) (string, error) {
	if err := e.RootDirs(dir); err != nil {
		return "", err
	}
	if err := backup.Clean(dir); err != nil {
		return "", err
	}
	now := e.S.Now()
	staging, err := backup.Staging(dir, now)
	if err != nil {
		return "", err
	}
	defer e.S.FS.RemoveAll(staging)
	part := "ext/" + m.ID
	switch ok, err := e.BackupData(m, filepath.Join(staging, filepath.FromSlash(part))); {
	case err != nil:
		return "", err
	case !ok:
		return "", nil
	}
	dest := filepath.Join(dir, backup.Name(dir, prefix, now))
	err = backup.Write(dest, staging, backup.Manifest{Abox: buildinfo.Version, CreatedAt: now.UTC().Format(time.RFC3339),
		Kind: backup.KindExtension, Parts: []backup.Part{{Name: part, Ext: &backup.ExtRef{ID: m.ID, Version: m.Version}}}})
	if err != nil {
		return "", fmt.Errorf("cannot write %s: %w", dest, err)
	}
	return dest, nil
}

// DataSubscribers are the installed extensions with a data.backup hook, in id order.
func (e *Extensions) DataSubscribers() ([]*ext.Manifest, error) {
	state, err := e.State()
	if err != nil {
		return nil, err
	}
	var out []*ext.Manifest
	for _, id := range state.IDs() {
		m := e.Cat[id]
		if m == nil || m.Data == nil || m.Data.Backup == "" {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// dataOptions: id's options from the deployed configuration (nil when unreadable).
func (e *Extensions) dataOptions(id string) map[string]any {
	cfg, ok := apply.ConfigAt(e.S.FS, e.P.ConfigDeployed)
	if !ok {
		return nil
	}
	desired, _ := ext.DesiredOf(e.Cat, cfg)
	return desired[id]
}

func (e *Extensions) emptyDir(p string) bool {
	entries, err := e.S.FS.ReadDir(p)
	return errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0)
}
