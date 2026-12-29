package life

import (
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// DevAccount is the person's account: made and adopted as the agents' account is, adopted only with its own
// marker, removed only when recorded. It has no linger and no Docker group (subordinate ids are
// the distribution's useradd's choice; nothing uses them).
type DevAccount struct {
	Account
	Service box.Paths
}

func NewDevAccount(svc *Account) *DevAccount {
	p := svc.P
	p.Marker = box.DevMarker
	a := &DevAccount{Account: *svc, Service: svc.P}
	a.Account.P = p
	return a
}

func (a *DevAccount) recordedDev() string {
	if in := box.ValidInstance(a.S.FS, a.P.Instance); in != nil {
		return in.DevAccount.Name
	}
	return ""
}

func (a *DevAccount) Name() string {
	if r := a.recordedDev(); r != "" {
		return r
	}
	return a.Service.User + box.DevSuffix
}

// EnsureDev makes or adopts the account, its home and work folder 0750, and refuses a name, group or home shared with
// the service or agents' account.
func (a *DevAccount) EnsureDev(record *sys.InstanceFile, others ...ServiceAccount) (ServiceAccount, error) {
	name := a.Name()
	for _, o := range others {
		if name == o.Name {
			return ServiceAccount{}, fmt.Errorf("the person's account cannot be the account %s", name)
		}
	}
	created := !a.exists(name)
	if !created {
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("account %s exists but is not an abox person's account, so abox will not use it", name)
		}
		a.info("reusing abox person's account %s", name)
	} else {
		fmt.Fprintf(sys.DetailsOf(a.Out), "\n== creating the person's account %s\n", name)
		if !a.accounts().Add(a.Ctx, name, a.homePath(name), box.DevMarker, a.Err) {
			return ServiceAccount{}, fmt.Errorf("could not create the person's account %s", name)
		}
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("created account %s without the abox person's marker", name)
		}
	}
	if err := a.clearGroups(name); err != nil {
		return ServiceAccount{}, err
	}
	e, ok := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
	if !ok {
		return ServiceAccount{}, fmt.Errorf("account %s cannot be read back", name)
	}
	group, _ := sys.GroupName(a.Ctx, a.S.Runner, e.GID)
	acct := ServiceAccount{Name: name, UID: e.UID, Group: group, Home: e.Home}
	if err := acct.Check(); err != nil {
		return ServiceAccount{}, err
	}
	for _, o := range others {
		if acct.UID == o.UID || acct.Group == o.Group || acct.Home == o.Home {
			return ServiceAccount{}, fmt.Errorf("the person's account %s shares a uid, group or home with %s, so abox will not use it", name, o.Name)
		}
	}
	dev := box.DevAccount{User: name, Group: group, UID: e.UID, Home: acct.Home}
	for _, row := range box.DevManifestRows(dev) {
		if err := a.Box.EnsureOwnedDir(row.Path, row.Owner, row.Group, row.Mode); err != nil {
			return ServiceAccount{}, fmt.Errorf("could not prepare %s: %w", row.Path, err)
		}
		if err := sys.StripACL(row.Path); err != nil {
			return ServiceAccount{}, fmt.Errorf("could not strip the ACLs of %s: %w", row.Path, err)
		}
	}
	if created {
		a.info("person's account %s (uid %s), home %s, no password, nologin", name, e.UID, acct.Home)
	}
	rec, err := box.NewInstanceAccount(acct.Name, acct.UID, acct.Group, acct.Home, box.DevMarker)
	if err != nil {
		return ServiceAccount{}, err
	}
	if err := record.Edit(func(in *box.Instance) error {
		in.DevAccount = rec
		in.AddPath(acct.Home, "dev-account-home")
		return nil
	}); err != nil {
		return ServiceAccount{}, err
	}
	return acct, nil
}

// RemoveDev removes the recorded, marked account and its home (no linger or user manager to stop: it has neither),
// after killing the account's processes.
func (a *DevAccount) RemoveDev(name string) error {
	if r := a.recordedDev(); r == "" || r != name {
		return fmt.Errorf("refusing to remove account %s: the instance manifest does not record it as the person's account", name)
	}
	if !a.exists(name) {
		return nil
	}
	if !a.markerOK(name) {
		return fmt.Errorf("refusing to remove account %s: missing the %s marker (no provenance)", name, box.DevMarker)
	}
	// userdel refuses an account in use: each try first kills the person's processes (an open session's TUI, what it
	// left), as the agents' removal does. Never in a test's sandbox, where the uid may be a real one.
	uid := ""
	if !a.Test {
		uid = a.accounts().UID(a.Ctx, name)
	}
	said := ""
	for i := 0; i < 5; i++ {
		if uid != "" && uid != "0" {
			_, _ = a.S.Runner.Run(a.Ctx, sys.Cmd{Name: "pkill", Args: []string{"-KILL", "-U", uid}, Quiet: true})
		}
		ok, out := a.accounts().Delete(a.Ctx, name)
		if ok {
			a.info("removed person's account %s", name)
			return nil
		}
		said = out
		a.sleep(time.Second)
	}
	if said == "" {
		said = "userdel failed"
	}
	return fmt.Errorf("could not remove the person's account %s: %s", name, said)
}

// checkDevAccount: an existing account of the person's name without the marker is a failure (never adopted).
func (p *Preflight) checkDevAccount(service string) {
	if service == "" {
		return
	}
	sp := p.P
	sp.User = service
	view := NewDevAccount(&Account{Ctx: p.Ctx, S: p.S, P: sp, Test: p.Test})
	name := view.Name()
	switch {
	case !view.exists(name):
		p.line("plan", "dev account", "will create "+name+" with marker "+box.DevMarker)
	case !view.markerOK(name):
		p.line("fail", "dev account", name+" exists but is not an abox person's account, so the installer will not use it")
	case view.recordedDev() == name:
		p.line("ok", "dev account", name+" (recorded, marker verified)")
	default:
		p.line("ok", "dev account", name+" (marker verified)")
	}
}
