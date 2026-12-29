package apply

import (
	"fmt"
	"io/fs"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Dev: the person's account, looked up once.
func (b *Box) Dev() box.DevAccount {
	if b.dev == nil {
		a := b.devNow()
		b.dev = &a
	}
	return *b.dev
}

// devNow: the person's account as the instance manifest records it now, else the default (box.DevAccountRecorded).
func (b *Box) devNow() box.DevAccount {
	lookup := b.LookupAccount
	if lookup == nil {
		lookup = func(name string) (box.Account, bool) { return sys.LookupAccount(b.ctx(), b.S.Runner, name) }
	}
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if err != nil {
		in = nil
	}
	return box.DevAccountRecorded(in, b.P, b.S.Getenv, lookup)
}

// HasDevHome: the person's account's home is on the box (a box the installer has not yet given it has none).
func (b *Box) HasDevHome() bool { return b.isDir(b.Dev().Home) }

// EnsureDevHomeDir makes path in the person's home, the person's own, as EnsureAgentsHomeDir does in the agents'.
func (b *Box) EnsureDevHomeDir(path, mode string) error {
	m, err := strconv.ParseUint(mode, 8, 32)
	if err != nil || m > 0o7777 {
		return fmt.Errorf("not a mode: %q", mode)
	}
	a := b.Dev()
	home, err := b.openAccountHome(a.User, a.UID, a.Group, a.Home)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.EnsureDir(path, fs.FileMode(m))
}
