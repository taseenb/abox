package box

import (
	"cmp"
	"path/filepath"
	"strings"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The agents' account: runs the harness's server, the agents and their trees, beside agentd's service account.
const (
	AgentSuffix = "-agent"
	// AgentMarker is the GECOS comment that marks the agents' account; it never contains the service account's marker.
	AgentMarker   = "abox-agent-account"
	AgentUserEnv  = "ABOX_AGENT_USER"
	AgentGroupEnv = "ABOX_AGENT_GROUP"
	AgentUIDEnv   = "ABOX_AGENT_UID_NUM"
	AgentHomeEnv  = "ABOX_AGENT_HOME"
)

// The workspace helper: a socket unit only the service account may connect to; it runs as the agents' account.
const (
	WorkspaceSocketUnit  = "abox-workspace.socket"
	WorkspaceServiceUnit = "abox-workspace@.service"
	WorkspaceWrapper     = "workspace-helper"
	WorkspaceSocket      = "/run/abox-workspace/socket"
	WorkspaceSocketEnv   = "ABOX_AGENTD_WORKSPACE_SOCKET"
)

type AgentAccount struct {
	User, Group, UID, Home string
}

// AgentAccountOf resolves ABOX_AGENT_USER (else NAME-agent), then ABOX_AGENT_* (test build only), lookup or /home/NAME.
func AgentAccountOf(p Paths, getenv func(string) string, lookup AccountLookup) AgentAccount {
	return AgentAccountNamed(p, strings.TrimSpace(testhooks.Getenv(getenv, AgentUserEnv)), getenv, lookup)
}

// AgentAccountNamed is AgentAccountOf for the account name (empty: the service account's name plus -agent).
func AgentAccountNamed(p Paths, name string, getenv func(string) string, lookup AccountLookup) AgentAccount {
	return accountNamed(p, name, AgentSuffix, getenv, lookup, AgentGroupEnv, AgentUIDEnv, AgentHomeEnv)
}

// accountNamed resolves an account: name (empty: the service account's name plus suffix), then each value from its
// environment variable (test build only), lookup, else the name's group and /home/NAME.
func accountNamed(p Paths, name, suffix string, getenv func(string) string, lookup AccountLookup, groupEnv, uidEnv, homeEnv string) AgentAccount {
	env := func(name string) string { return strings.TrimSpace(testhooks.Getenv(getenv, name)) }
	if name == "" {
		name = p.User + suffix
	}
	var found Account
	if lookup != nil {
		found, _ = lookup(name)
	}
	return AgentAccount{
		User:  name,
		Group: cmp.Or(env(groupEnv), found.Group, name),
		UID:   cmp.Or(env(uidEnv), found.UID),
		Home:  cmp.Or(env(homeEnv), found.Home, p.Root+"/home/"+name),
	}
}

func (a AgentAccount) Workspace() string { return a.Home + "/workspace" }

func (a AgentAccount) TreeOf(slug string) string {
	return a.Workspace() + "/" + strings.ReplaceAll(slug, "/", "__")
}

// SkillsStore: root's skills folder outside the agents' home, bound read-only at AGENT_HOME/.agents/skills (no rename
// in their home can change it).
func SkillsStore(p Paths) string { return filepath.Join(p.StateDir, "skills", "store") }

// ConfigSyncState: config sync's bases, which an uninstall keeps.
func ConfigSyncState(p Paths) string { return filepath.Join(p.StateDir, "config-sync.json") }

func ReposDir(p Paths) string { return p.Home + "/repos" }

func RepoOf(p Paths, slug string) string {
	return filepath.Join(ReposDir(p), strings.ReplaceAll(slug, "/", "__")+".git")
}

// AgentManifestRows: ~/.config is root's, as the service account's is; the agents write no configuration there.
func AgentManifestRows(a AgentAccount, phase2 bool) []ManifestRow {
	rows := []ManifestRow{
		{a.Home, a.User, a.Group, 0o750},
		{a.Home + "/workspace", a.User, a.Group, 0o750},
	}
	if !phase2 {
		return rows
	}
	return append(rows,
		ManifestRow{a.Home + "/.config", "root", "root", 0o755},
		// the skills store's mount point: root's and empty, so a rename of ~/.agents changes nothing the agents read
		ManifestRow{a.Home + "/.agents", "root", "root", 0o755},
		ManifestRow{a.Home + "/.agents/skills", "root", "root", 0o755},
		ManifestRow{a.Home + "/.local", a.User, a.Group, 0o755},
		ManifestRow{a.Home + "/.local/share", a.User, a.Group, 0o755},
		ManifestRow{a.Home + "/.local/share/abox", a.User, a.Group, 0o700},
		ManifestRow{a.Home + "/.cache", a.User, a.Group, 0o755},
		ManifestRow{a.Home + "/.config/systemd", a.User, a.Group, 0o755},
		ManifestRow{a.Home + "/.config/systemd/user", a.User, a.Group, 0o755},
	)
}
