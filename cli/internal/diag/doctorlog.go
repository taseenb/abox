package diag

import (
	"context"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io"
	"io/fs"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// OpenLog runs before any check; the file is never opened through a link at its name (a root writer).
func OpenLog(ctx context.Context, s sys.Session, p box.Paths, root bool) (string, io.WriteCloser, error) {
	group := apply.LogGroup(ctx, s)
	b := apply.New(ctx, s, p, root)
	if err := b.EnsureOwnedDir(p.LogDir, "root", group, 0o750); err != nil {
		return "", nil, fmt.Errorf("cannot prepare %s: %w", p.LogDir, err)
	}
	path := filepath.Join(p.LogDir, "doctor-"+s.Now().UTC().Format("20060102T150405Z")+".log")
	f, err := s.FS.CreateWriter(path, 0o640)
	if err != nil {
		return "", nil, fmt.Errorf("cannot write %s: %w", path, err)
	}
	if !testhooks.Test(s.Getenv) {
		gid := 0
		if id, ok := sys.LookupGroupID(ctx, s.Runner, group); ok {
			_, _ = fmt.Sscan(id, &gid)
		}
		if err := s.FS.Lchown(path, 0, gid); err != nil {
			_ = f.Close()
			return "", nil, fmt.Errorf("cannot own %s: %w", path, err)
		}
	}
	link := filepath.Join(p.LogDir, "latest-doctor.log")
	if info, err := s.FS.Lstat(link); err == nil && info.Mode()&fs.ModeDir == 0 {
		_ = s.FS.Remove(link)
	}
	if err := s.FS.Symlink(path, link); err != nil {
		_ = f.Close()
		return "", nil, fmt.Errorf("cannot link %s: %w", link, err)
	}
	return path, f, nil
}
