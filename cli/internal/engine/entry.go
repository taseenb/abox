package engine

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const entryTimeout = 30

// checkEntry: before an add or update applies anything, m's entry is imported as the extension's dynamic account in its
// sandbox (no network or credentials, Node's permission model), and every op, service, check and data hook without a
// command must be among its exports; a missing one refuses the convergence, named.
func (e *Extensions) checkEntry(m *ext.Manifest) error {
	if m.Entry == "" || len(m.EntryExports()) == 0 {
		return nil
	}
	s, err := e.sandboxOf(m)
	if err != nil {
		return err
	}
	e.hooks++
	unit := fmt.Sprintf("abox-exports-%s_%d-%d", m.ID, os.Getpid(), e.hooks)
	exec := append([]string{ext.NodeBin(e.P.Tree)}, ext.ExportsArgs(m.Dir, m.Entry)...)
	for i := 1; i < len(exec); i++ {
		exec[i] = strings.ReplaceAll(exec[i], "$", "$$")
	}
	mark := ext.NewExportsMark()
	c := sys.Cmd{Name: "systemd-run", Stdin: strings.NewReader(mark + "\n"), Args: sys.TransientArgs(sys.Transient{Unit: unit, Properties: m.ImportProperties(unit+".service", s, entryTimeout),
		Setenv: []string{sandboxPath}, Exec: exec}), Timeout: entryTimeout*time.Second + CheckGrace, Stderr: e.S.Err}
	res, err := e.S.Runner.Run(e.Ctx, c)
	switch {
	case err != nil:
		return e.stopped(fmt.Errorf("%s does not import: %w", m.Entry, err))
	case !res.OK():
		return fmt.Errorf("%s does not import (exit %d). Its output is above", m.Entry, res.ExitCode)
	}
	problems, old, err := ext.MissingExports(m, res.Stdout, mark)
	switch {
	case err != nil:
		return err
	case old:
		return fmt.Errorf("%s needs Node 26 or later, and the box's Node is older", m.Entry)
	case len(problems) > 0:
		// each problem names the extension, as ext validate prints it; the apply's error names it once
		for i, p := range problems {
			problems[i] = strings.TrimPrefix(p, "extension "+m.ID+": ")
		}
		return fmt.Errorf("the extension was refused and nothing was applied: %s", strings.Join(problems, "; "))
	}
	return nil
}
