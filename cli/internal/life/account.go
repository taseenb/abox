package life

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Account struct {
	Ctx      context.Context
	S        sys.Session
	P        box.Paths
	Box      *apply.Box
	Test     bool
	Out, Err io.Writer
	Sleep    func(time.Duration)
}

type ServiceAccount struct {
	Name, UID, Group, Home string
}

var (
	accountName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	accountUID  = regexp.MustCompile(`^[0-9]{1,10}$`)
)

// Check runs before the manifest records an account: uninstall trusts the recorded home as a root it may remove.
func (a ServiceAccount) Check() error {
	switch {
	case !accountName.MatchString(a.Name):
		return fmt.Errorf("the service account's name %q is not one abox makes", a.Name)
	case !accountUID.MatchString(a.UID):
		return fmt.Errorf("the service account's uid %q is not a number", a.UID)
	case !accountName.MatchString(a.Group):
		return fmt.Errorf("the service account's group %q is not a group name", a.Group)
	case !strings.HasPrefix(a.Home, "/") || a.Home == "/" || filepath.Clean(a.Home) != a.Home || strings.ContainsAny(a.Home, "\n\x00"):
		return fmt.Errorf("the service account's home %q is not a clean absolute path", a.Home)
	}
	return nil
}

func (a *Account) accounts() sys.Accounts { return sys.Accounts{R: a.S.Runner} }

func (a *Account) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *Account) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(a.Out), "   "+format+"\n", args...)
}

func (a *Account) exists(name string) bool {
	_, ok := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
	return name != "" && ok
}

func (a *Account) markerOK(name string) bool {
	e, ok := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
	return name != "" && ok && strings.Contains(e.GECOS, a.P.Marker)
}

func (a *Account) homePath(name string) string {
	if a.Test {
		return a.P.Root + "/home/" + name
	}
	return "/home/" + name
}

func (a *Account) recorded() string {
	if in := box.ValidInstance(a.S.FS, a.P.Instance); in != nil {
		return in.Account.Name
	}
	return ""
}

func (a *Account) Pick() string {
	if r := a.recorded(); r != "" && a.markerOK(r) {
		return r
	}
	for n := 1; n <= 99; n++ {
		name := "abox"
		if n > 1 {
			name = fmt.Sprintf("abox-%d", n)
		}
		if !a.exists(name) {
			return name
		}
	}
	return ""
}

func (a *Account) clearGroups(name string) error {
	if a.Test {
		return nil
	}
	groups, _ := sys.SupplementaryGroups(a.Ctx, a.S.Runner, name)
	var extra []string
	for _, g := range groups {
		if g != name && g != "" {
			extra = append(extra, g)
		}
	}
	if len(extra) == 0 {
		return nil
	}
	fmt.Fprintf(a.Err, "abox: warning: %s is in other groups (%s). Removing it from them.\n", name, strings.Join(extra, ","))
	if !a.accounts().ClearGroups(a.Ctx, name, a.Err) {
		return fmt.Errorf("could not remove %s from its supplementary groups", name)
	}
	return nil
}

func (a *Account) create(name string) error {
	home := a.homePath(name)
	fmt.Fprintf(sys.DetailsOf(a.Out), "\n== creating service account %s\n", name)
	if !a.accounts().Add(a.Ctx, name, home, a.P.Marker, a.Err) {
		return fmt.Errorf("could not create service account %s", name)
	}
	if !a.markerOK(name) {
		return fmt.Errorf("created account %s without the abox marker", name)
	}
	if err := a.clearGroups(name); err != nil {
		return err
	}
	if err := a.Box.EnsureOwnedDir(home, name, name, 0o750); err != nil {
		return fmt.Errorf("could not prepare %s: %w", home, err)
	}
	if !a.Test && !a.accounts().Linger(a.Ctx, name, true) {
		fmt.Fprintf(a.Err, "abox: warning: could not enable linger for %s. Its user units need it.\n", name)
	}
	e, _ := sys.LookupPasswd(a.Ctx, a.S.Runner, name)
	a.info("service account %s (uid %s), home %s, no password, nologin", name, e.UID, home)
	return nil
}

func (a *Account) Ensure(record *sys.InstanceFile) (ServiceAccount, error) {
	name := a.Pick()
	if name == "" {
		return ServiceAccount{}, fmt.Errorf("no free abox service-account name (abox..abox-99)")
	}
	if a.exists(name) {
		if !a.markerOK(name) {
			return ServiceAccount{}, fmt.Errorf("account %s exists but is not an abox service account, so abox will not use it", name)
		}
		a.info("reusing abox service account %s", name)
		if err := a.clearGroups(name); err != nil {
			return ServiceAccount{}, err
		}
	} else if err := a.create(name); err != nil {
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
	rec, err := box.NewInstanceAccount(acct.Name, acct.UID, acct.Group, acct.Home, a.P.Marker)
	if err != nil {
		return ServiceAccount{}, err
	}
	if err := record.Edit(func(in *box.Instance) error {
		in.Account = rec
		in.AddPath(acct.Home, "account-home")
		return nil
	}); err != nil {
		return ServiceAccount{}, err
	}
	return acct, nil
}

// Remove: only a recorded name with its marker; its user manager stopped, then userdel --remove up to five times.
func (a *Account) Remove(name string) error {
	if r := a.recorded(); r == "" || r != name {
		return fmt.Errorf("refusing to remove account %s: the instance manifest does not record it as the service account", name)
	}
	if !a.exists(name) {
		return nil
	}
	if !a.markerOK(name) {
		return fmt.Errorf("refusing to remove account %s: missing the %s marker (no provenance)", name, a.P.Marker)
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
			a.info("removed service account %s", name)
			return nil
		}
		said = out
		a.sleep(time.Second)
	}
	if said == "" {
		said = "userdel failed"
	}
	return fmt.Errorf("could not remove service account %s: %s", name, said)
}
