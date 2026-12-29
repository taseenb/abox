package life

import (
	"fmt"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// WebAccount is the web server's account: a system account with no home and no login, made, adopted and removed under
// the service account's rules (Account): an existing account of its name is adopted only with its own marker (abox-
// web-account), and only a recorded one is removed. It is in no group but its own: the unit gives it the service
// account's group (SupplementaryGroups=), so nothing else that runs as it gains that group.
type WebAccount struct {
	Account
	Service box.Paths
}

func NewWebAccount(svc *Account) *WebAccount {
	p := svc.P
	p.Marker = box.WebMarker
	a := &WebAccount{Account: *svc, Service: svc.P}
	a.Account.P = p
	return a
}

func (a *WebAccount) recordedWeb() string {
	if in := box.ValidInstance(a.S.FS, a.P.Instance); in != nil {
		return in.WebAccount.Name
	}
	return ""
}

func (a *WebAccount) Name() string {
	if r := a.recordedWeb(); r != "" {
		return r
	}
	return a.Service.User + box.WebSuffix
}

// EnsureWeb: made (useradd --system, no home) or adopted by its marker, refused when it shares a uid or a group with
// the service or agents' account.
func (a *WebAccount) EnsureWeb(record *sys.InstanceFile, others ...ServiceAccount) (ServiceAccount, error) {
	name := a.Name()
	var names []string
	for _, o := range others {
		names = append(names, o.Name)
		if name == o.Name {
			return ServiceAccount{}, fmt.Errorf("the web account cannot be the account %s", name)
		}
	}
	if a.exists(name) {
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("account %s exists but is not an abox web account, so abox will not use it", name)
		}
		a.info("reusing abox web account %s", name)
	} else {
		fmt.Fprintf(sys.DetailsOf(a.Out), "\n== creating the web account %s\n", name)
		if !a.accounts().AddSystem(a.Ctx, name, box.WebMarker, a.Err) {
			return ServiceAccount{}, fmt.Errorf("could not create the web account %s", name)
		}
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("created account %s without the abox web marker", name)
		}
		e, _ := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
		a.info("web account %s (uid %s), no home, no password, nologin", name, e.UID)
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
		if acct.UID == o.UID || acct.Group == o.Group {
			return ServiceAccount{}, fmt.Errorf("the web account %s shares a uid or a group with %s, so abox will not use it", name, joinOr(names))
		}
	}
	rec, err := box.NewInstanceAccount(acct.Name, acct.UID, acct.Group, acct.Home, box.WebMarker)
	if err != nil {
		return ServiceAccount{}, err
	}
	if err := record.Edit(func(in *box.Instance) error { in.WebAccount = rec; return nil }); err != nil {
		return ServiceAccount{}, err
	}
	return acct, nil
}

func joinOr(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	out := names[0]
	for _, n := range names[1 : len(names)-1] {
		out += ", " + n
	}
	return out + " or " + names[len(names)-1]
}

func (a *WebAccount) RemoveWeb(name string) error {
	if r := a.recordedWeb(); r == "" || r != name {
		return fmt.Errorf("refusing to remove account %s: the instance manifest does not record it as the web account", name)
	}
	if !a.exists(name) {
		return nil
	}
	if !a.markerOK(name) {
		return fmt.Errorf("refusing to remove account %s: missing the %s marker (no provenance)", name, box.WebMarker)
	}
	said := ""
	for i := 0; i < 5; i++ {
		ok, out := a.accounts().DeleteSystem(a.Ctx, name)
		if ok {
			a.info("removed web account %s", name)
			return nil
		}
		said = out
		a.sleep(time.Second)
	}
	if said == "" {
		said = "userdel failed"
	}
	return fmt.Errorf("could not remove the web account %s: %s", name, said)
}
