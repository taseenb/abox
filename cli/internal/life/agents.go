package life

import (
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// AgentsAccount is the agents' account: adopted only with its own marker, removed only when recorded.
type AgentsAccount struct {
	Account
	Service box.Paths
}

func NewAgentsAccount(svc *Account) *AgentsAccount {
	p := svc.P
	p.Marker = box.AgentMarker
	a := &AgentsAccount{Account: *svc, Service: svc.P}
	a.Account.P = p
	return a
}

func (a *AgentsAccount) recordedAgents() string {
	if in := box.ValidInstance(a.S.FS, a.P.Instance); in != nil {
		return in.AgentAccount.Name
	}
	return ""
}

func (a *AgentsAccount) Name() string {
	if r := a.recordedAgents(); r != "" {
		return r
	}
	return a.Service.User + box.AgentSuffix
}

func (a *AgentsAccount) EnsureAgents(record *sys.InstanceFile) (ServiceAccount, error) {
	name := a.Name()
	if name == a.Service.User {
		return ServiceAccount{}, fmt.Errorf("the agents' account cannot be the service account %s", name)
	}
	if a.exists(name) {
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("account %s exists but is not an abox agents' account, so abox will not use it", name)
		}
		a.info("reusing abox agents' account %s", name)
		if err := a.clearGroups(name); err != nil {
			return ServiceAccount{}, err
		}
	} else {
		home := a.homePath(name)
		fmt.Fprintf(sys.DetailsOf(a.Out), "\n== creating the agents' account %s\n", name)
		if !a.accounts().Add(a.Ctx, name, home, box.AgentMarker, a.Err) {
			return ServiceAccount{}, fmt.Errorf("could not create the agents' account %s", name)
		}
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("created account %s without the abox agents' marker", name)
		}
		if err := a.clearGroups(name); err != nil {
			return ServiceAccount{}, err
		}
		if err := a.Box.EnsureOwnedDir(home, name, name, 0o750); err != nil {
			return ServiceAccount{}, fmt.Errorf("could not prepare %s: %w", home, err)
		}
		e, _ := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
		a.info("agents' account %s (uid %s), home %s, no password, nologin", name, e.UID, home)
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
	if acct.Group == a.Service.Group || acct.Home == a.Service.Home {
		return ServiceAccount{}, fmt.Errorf("the agents' account %s shares the service account's group or home", name)
	}
	rec, err := box.NewInstanceAccount(acct.Name, acct.UID, acct.Group, acct.Home, box.AgentMarker)
	if err != nil {
		return ServiceAccount{}, err
	}
	if err := record.Edit(func(in *box.Instance) error {
		in.AgentAccount = rec
		in.AddPath(acct.Home, "agent-account-home")
		return nil
	}); err != nil {
		return ServiceAccount{}, err
	}
	return acct, nil
}

func (a *AgentsAccount) RemoveAgents(name string) error {
	if r := a.recordedAgents(); r == "" || r != name {
		return fmt.Errorf("refusing to remove account %s: the instance manifest does not record it as the agents' account", name)
	}
	if !a.exists(name) {
		return nil
	}
	if !a.markerOK(name) {
		return fmt.Errorf("refusing to remove account %s: missing the %s marker (no provenance)", name, box.AgentMarker)
	}
	uid := a.accounts().UID(a.Ctx, name)
	a.accounts().Linger(a.Ctx, name, false)
	if uid != "" {
		unit := "user@" + uid + ".service"
		sys.SystemctlWarn(a.Ctx, a.S.Runner, a.Box.Warn, "stop", unit)
		for i := 0; i < 50; i++ {
			if sys.Systemctl(a.Ctx, a.S.Runner, "is-active", "--quiet", unit) != nil {
				break
			}
			a.sleep(200 * time.Millisecond)
		}
	}
	said := ""
	for i := 0; i < 5; i++ {
		ok, out := a.accounts().Delete(a.Ctx, name)
		if ok {
			a.info("removed agents' account %s", name)
			return nil
		}
		said = out
		a.sleep(time.Second)
	}
	if said == "" {
		said = "userdel failed"
	}
	return fmt.Errorf("could not remove the agents' account %s: %s", name, said)
}
