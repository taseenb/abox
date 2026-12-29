package engine

import (
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// devAccount: the person's account (a rollback's Extensions has no Box).
func (e *Extensions) devAccount() box.DevAccount {
	if e.B != nil {
		return e.B.Dev()
	}
	in, err := box.LoadInstance(e.S.FS, e.P.Instance)
	if err != nil {
		in = nil
	}
	return box.DevAccountRecorded(in, e.P, e.S.Getenv, func(name string) (box.Account, bool) {
		return sys.LookupAccount(e.Ctx, e.S.Runner, name)
	})
}

// convergeDev gives the person's account m's agents block with its own home and uid (one toolchain per account,
// none shared writable): agents.dirs made in its home, its own, and agents.path and agents.env recorded under DevKey
// beside the agents' (undone with them). A box without the person's home yet has nothing to give, and a block with
// agents.person false gives nothing (the converge's sweep undoes a record an older one made).
func (e *Extensions) convergeDev(id string, m *ext.Manifest, options map[string]any) error {
	a := m.Agents
	if !a.ForPerson() || e.B == nil || !e.B.HasDevHome() {
		return nil
	}
	dev := e.B.Dev()
	for _, d := range a.Dirs {
		if err := e.B.EnsureDevHomeDir(filepath.Join(dev.Home, d), "0755"); err != nil {
			return err
		}
	}
	if len(a.Path) == 0 && len(a.Env) == 0 {
		return nil
	}
	resolved, err := e.agentsAt(a, placeholders{options: options, home: dev.Home, uid: dev.UID}, dev.Home)
	if err != nil {
		return err
	}
	return e.assert(id, entryWith(ext.KindAgents, ext.DevKey, ext.EntryData{Path: resolved.Path, Env: resolved.Env}))
}
