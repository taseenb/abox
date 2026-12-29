package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// pageDir: id's page folder, /etc/abox/pages/ID.
func (e *Extensions) pageDir(id string) (string, error) {
	_, dir, err := e.resolve(ext.PagesRoot + "/" + id)
	return dir, err
}

// pageStripTimeout bounds one .ts file's stripping.
const pageStripTimeout = 30 * time.Second

// pageFiles: m's page files' contents in m.Page's order; a .ts is stripped of types by the box's Node as root under the
// permission model, fed on stdin (it reads no file). The first failure is the error, with file:line:col, before any
// file is placed.
func (e *Extensions) pageFiles(m *ext.Manifest) ([][]byte, error) {
	var out [][]byte
	for _, rel := range m.Page {
		src := m.PageSource(rel)
		if src == "" {
			out = append(out, m.PageShell())
			continue
		}
		data, err := e.S.FS.ReadFile(filepath.Join(m.Dir, filepath.FromSlash(src)))
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", src, err)
		}
		if !ext.PageStripped(src) {
			out = append(out, data)
			continue
		}
		res, err := sys.RunNode(e.Ctx, e.S, sys.Cmd{Name: ext.NodeBin(e.P.Tree), Args: ext.PageStripArgs(src),
			Stdin: bytes.NewReader(data), CleanEnv: true, Timeout: pageStripTimeout})
		switch {
		case err != nil && !res.OK() && len(res.Stderr) == 0:
			return nil, e.stopped(fmt.Errorf("its page's %s cannot be stripped: %w", src, err))
		case !res.OK():
			return nil, fmt.Errorf("its page cannot be stripped, so nothing was placed: %s", strings.TrimSpace(string(res.Stderr)))
		}
		out = append(out, res.Stdout)
	}
	return out, nil
}

// page journals m's page folder and files, then writes each under /etc/abox/pages/ID/ (folders 0755, files 0644, root's)
// when it differs. A file the page no longer has goes with the sweep.
func (e *Extensions) page(id string, m *ext.Manifest) error {
	files, err := e.pageFiles(m)
	if err != nil {
		return err
	}
	entries := []ext.Entry{entry(ext.KindPage, id)}
	for _, t := range m.PageTargets() {
		entries = append(entries, entry(ext.KindFile, t))
	}
	if err := e.assert(id, entries...); err != nil {
		return err
	}
	for i, data := range files {
		_, path, err := e.resolve(m.PageTargets()[i])
		if err != nil {
			return err
		}
		if err := e.RootDirs(filepath.Dir(path)); err != nil {
			return err
		}
		if old, err := e.S.FS.ReadFile(path); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := e.B.WriteRoot(path, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
