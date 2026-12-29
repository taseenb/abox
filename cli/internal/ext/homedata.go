package ext

import (
	"slices"
	"strings"
)

// HomeDataDirs: the data folders in the agents' home (~/REL).
func (m *Manifest) HomeDataDirs() []string {
	return slices.DeleteFunc(m.DataDirs(), func(d string) bool { return !strings.HasPrefix(d, "~/") })
}

// checkHookFolders: a data hook runs as the agents for folders in their home and as root for the others, never both: the
// agents own the first and can put a link there, which root would follow.
func (m *Manifest) checkHookFolders(p *problems) {
	if (m.Data.Backup != "" || m.Data.Restore != "") && len(m.HomeDataDirs()) > 0 && len(m.RootDataDirs()) > 0 {
		p.add("data: with a backup and a restore, the data folders are all in the agents' home (~/…) or all outside it. " +
			"The hooks run as the agents for the first and as root for the others")
	}
}

// HookAccount: the account a data hook runs as when its folders are in the agents' home; none (root) without a User.
type HookAccount struct {
	User, Group string
	// Groups: supplementary groups.
	Groups []string
}

// AgentsHook: m's data hooks' account over the agents' (user, group). A harness's hook runs in the harness's own group,
// as its unit does (HarnessGroup).
func (m *Manifest) AgentsHook(user, group string) HookAccount {
	if IsHarness(m) {
		return HookAccount{User: user, Group: HarnessGroup(m.ID), Groups: []string{group}}
	}
	return HookAccount{User: user, Group: group}
}

func (a HookAccount) lines() []string {
	if a.User == "" {
		return nil
	}
	out := []string{"User=" + a.User, "Group=" + a.Group}
	if len(a.Groups) > 0 {
		out = append(out, "SupplementaryGroups="+strings.Join(a.Groups, " "))
	}
	return out
}

// shownHomes: the hidden homes that something is bound into: a check's copies (Reads) and a data hook's folders
// (HomeDirs). systemd binds nothing into a home that ProtectHome=yes or InaccessiblePaths= hides, so these homes are left
// out of InaccessiblePaths= and are empty but for the binds: covered by ProtectHome=tmpfs (/home and /root), or, for a data
// hook's elsewhere, by a tmpfs of its own (bare). A check's home elsewhere stays hidden.
func (s Sandbox) shownHomes() (covered, bare []string) {
	reads := make([]string, len(s.Reads))
	for i, r := range s.Reads {
		reads[i] = r[strings.LastIndex(r, ":")+1:]
	}
	for _, h := range s.Host.Homes {
		holds := func(p string) bool { return under(p, h) }
		data := slices.ContainsFunc(s.HomeDirs, holds)
		switch {
		case !data && !slices.ContainsFunc(reads, holds), h == s.P.Root+"/home":
		case under(h, s.P.Root+"/home"), under(h, s.P.Root+"/root"):
			covered = Add(covered, h)
		case data:
			bare = Add(bare, h)
		}
	}
	return covered, bare
}
