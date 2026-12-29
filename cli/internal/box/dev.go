package box

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The person's account: the sessions a person opens and their folders, beside the agents' account. The agents
// never reach its home, and it holds the only right to push through the gateway.
const (
	DevSuffix = "-dev"
	// DevMarker is the GECOS comment that marks the person's account; it never contains another account's marker.
	DevMarker   = "abox-dev-account"
	DevUserEnv  = "ABOX_DEV_USER"
	DevGroupEnv = "ABOX_DEV_GROUP"
	DevUIDEnv   = "ABOX_DEV_UID_NUM"
	DevHomeEnv  = "ABOX_DEV_HOME"
)

// DevAccount has the agents' account's shape; its folders are under Work.
type DevAccount AgentAccount

// DevAccountOf resolves ABOX_DEV_USER (else NAME-dev), then ABOX_DEV_* (test build only), lookup or /home/NAME.
func DevAccountOf(p Paths, getenv func(string) string, lookup AccountLookup) DevAccount {
	return DevAccountNamed(p, strings.TrimSpace(testhooks.Getenv(getenv, DevUserEnv)), getenv, lookup)
}

// DevAccountNamed is DevAccountOf for the account name (empty: the service account's name plus -dev).
func DevAccountNamed(p Paths, name string, getenv func(string) string, lookup AccountLookup) DevAccount {
	return DevAccount(accountNamed(p, name, DevSuffix, getenv, lookup, DevGroupEnv, DevUIDEnv, DevHomeEnv))
}

// Work holds the person's session folders, one per unit.
func (a DevAccount) Work() string { return a.Home + "/work" }

// DevManifestRows: the home and its work folder, the account's and 0750.
func DevManifestRows(a DevAccount) []ManifestRow {
	return []ManifestRow{
		{a.Home, a.User, a.Group, 0o750},
		{a.Work(), a.User, a.Group, 0o750},
	}
}
