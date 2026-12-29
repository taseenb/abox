package apply

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func LogGroup(ctx context.Context, s sys.Session) string {
	if g := s.Getenv("ABOX_LOG_GROUP"); g != "" {
		return g
	}
	if _, ok := sys.GroupName(ctx, s.Runner, "adm"); ok {
		return "adm"
	}
	return "root"
}

func (b *Box) ManifestInstall(phase2 bool) error {
	var first error
	err := b.manifestApply(phase2, LogGroup(b.ctx(), b.S), func(path string, err error) {
		first = fmt.Errorf("could not prepare %s: %w", path, err)
	}, true)
	if err != nil {
		return err
	}
	return first
}

// ManifestApply converges every ownership-manifest directory to its owner, group and mode. Service-home directories go
// through EnsureHomeDir (no link followed out); a failure there stops the apply, others go to failed and it goes on.
func (b *Box) ManifestApply(phase2 bool, logGroup string, failed func(path string, err error)) error {
	return b.manifestApply(phase2, logGroup, failed, false)
}

func (b *Box) manifestApply(phase2 bool, logGroup string, failed func(path string, err error), stop bool) error {
	for _, row := range box.OwnedRows(b.P, phase2, logGroup) {
		if row.Path == "" || row.Path == "/" {
			return fmt.Errorf("refusing to manage unsafe path: '%s'", row.Path)
		}
		if strings.HasPrefix(row.Path, b.P.Home+"/") {
			if err := b.EnsureHomeDir(row.Path, row.Owner, row.Group, fmt.Sprintf("%04o", uint32(row.Mode))); err != nil {
				return fmt.Errorf("could not prepare %s: %w", row.Path, err)
			}
			continue
		}
		if err := b.EnsureOwnedDir(row.Path, row.Owner, row.Group, row.Mode); err != nil {
			if failed != nil {
				failed(row.Path, err)
			}
			if stop {
				return nil
			}
		}
	}
	agents := b.Agents()
	for _, row := range box.AgentManifestRows(agents, phase2) {
		if row.Path == "" || row.Path == "/" || agents.Home == "" || agents.Home == b.P.Home {
			return fmt.Errorf("refusing to manage unsafe path: '%s'", row.Path)
		}
		if strings.HasPrefix(row.Path, agents.Home+"/") {
			if err := b.ensureDirIn(agents.Home, row.Path, row.Owner, row.Group, row.Mode); err != nil {
				return fmt.Errorf("could not prepare %s: %w", row.Path, err)
			}
			continue
		}
		if err := b.EnsureOwnedDir(row.Path, row.Owner, row.Group, row.Mode); err != nil {
			if failed != nil {
				failed(row.Path, err)
			}
			if stop {
				return nil
			}
		}
	}
	return nil
}

// EnsureOwnedDir never goes through a link (abox never makes these links; refusing is the safe direction).
func (b *Box) EnsureOwnedDir(dir, owner, group string, mode fs.FileMode) error {
	return b.ensureOwnedDir(dir, mode, func() (int, int, error) {
		uid, err := b.userID(owner)
		if err != nil {
			return 0, 0, err
		}
		gid, err := b.groupID(group)
		return uid, gid, err
	})
}

// EnsureOwnedDirID is EnsureOwnedDir with a numeric owner and group (no account needed): the folder only, never below.
func (b *Box) EnsureOwnedDirID(dir string, uid, gid int, mode fs.FileMode) error {
	return b.ensureOwnedDir(dir, mode, func() (int, int, error) { return uid, gid, nil })
}

func (b *Box) ensureOwnedDir(dir string, mode fs.FileMode, ids func() (int, int, error)) error {
	if info, err := b.S.FS.Lstat(dir); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("refusing to manage a symbolic link: %s (remove it, then re-run)", dir)
	}
	uid, gid := -1, -1
	if b.Owners {
		var err error
		if uid, gid, err = ids(); err != nil {
			return err
		}
	}
	return b.S.FS.OwnDir(dir, mode, uid, gid)
}
