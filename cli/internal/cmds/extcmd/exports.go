package extcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `ext validate` imports the entry under Node 26's permission model (folder read-only; no write, network, child process
// or worker) and lists the manifest's names the entry does not export. Without Node 26 it says so: the box checks again
// before applying an add or update.

const exportsTimeout = 20 * time.Second

const exportsNote = "the entry's exports are checked on the box before it is added, because this machine has no Node 26"

// checkExports: m's command-less declarations against the entry's exports, the tree written to a fresh folder.
func checkExports(ctx context.Context, e *cli.Env, m *ext.Manifest, tree exttree.Tree) (problems, notes []string) {
	if m.Entry == "" || len(m.EntryExports()) == 0 {
		return nil, nil
	}
	tmp, err := e.FS.MkdirTemp("", "abox-exports-")
	if err != nil {
		return nil, []string{exportsNote}
	}
	defer func() { _ = e.FS.RemoveAll(tmp) }()
	// the folder with its links resolved, as Node 26's permission model compares the entry's real path (a Mac's TMPDIR
	// is a link)
	real, err := realDir(e, tmp)
	if err != nil {
		return nil, []string{exportsNote}
	}
	dir := filepath.Join(real, m.ID)
	if err := exttree.Write(e.FS, dir, tree, nil); err != nil {
		return nil, []string{exportsNote}
	}
	mark := ext.NewExportsMark()
	res, err := e.Runner.Run(ctx, sys.Cmd{Name: nodeOf(ctx, e), Args: ext.ExportsArgs(dir, m.Entry), CleanEnv: true, Timeout: exportsTimeout,
		Stdin: strings.NewReader(mark + "\n")})
	switch {
	case errors.Is(err, sys.ErrNotFound):
		return nil, []string{exportsNote}
	case err != nil:
		return []string{fmt.Sprintf("extension %s: %s does not import: %v", m.ID, m.Entry, err)}, nil
	case !res.OK():
		return []string{fmt.Sprintf("extension %s: %s does not import: %s", m.ID, m.Entry, lastLine(res.Stderr))}, nil
	}
	problems, old, err := ext.MissingExports(m, res.Stdout, mark)
	switch {
	case err != nil:
		return []string{err.Error()}, nil
	case old:
		return nil, []string{exportsNote}
	}
	return problems, nil
}

func nodeOf(ctx context.Context, e *cli.Env) string {
	if p, err := e.BoxPaths(ctx, false); err == nil {
		bin := ext.NodeBin(p.Tree)
		if _, err := e.FS.Stat(bin); err == nil {
			return bin
		}
	}
	return "node"
}

func lastLine(b []byte) string {
	lines := slices.DeleteFunc(strings.Split(string(b), "\n"), func(s string) bool { return strings.TrimSpace(s) == "" })
	if len(lines) == 0 {
		return "it exits non-zero"
	}
	return lines[len(lines)-1]
}

const pageStripNote = "the page's TypeScript is checked on the box when the page is placed, because this machine has no Node"

// checkPageStrip: each page .ts stripped with the local Node, as the box does; the first failure is the problem.
func checkPageStrip(ctx context.Context, e *cli.Env, m *ext.Manifest, tree exttree.Tree) (problems, notes []string) {
	var sources []string
	for _, rel := range m.Page {
		if src := m.PageSource(rel); ext.PageStripped(src) {
			sources = append(sources, src)
		}
	}
	if len(sources) == 0 {
		return nil, nil
	}
	for _, src := range sources {
		res, err := e.Runner.Run(ctx, sys.Cmd{Name: nodeOf(ctx, e), Args: ext.PageStripArgs(src),
			Stdin: bytes.NewReader(tree.Files[src]), CleanEnv: true, Timeout: exportsTimeout})
		switch {
		case errors.Is(err, sys.ErrNotFound):
			return nil, []string{pageStripNote}
		case !res.OK():
			return []string{fmt.Sprintf("extension %s: the TypeScript of its page cannot be stripped: %s", m.ID, lastLine(res.Stderr))}, nil
		case err != nil:
			return []string{fmt.Sprintf("extension %s: its page's %s cannot be stripped: %v", m.ID, src, err)}, nil
		}
	}
	return nil, nil
}
