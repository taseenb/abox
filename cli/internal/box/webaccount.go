package box

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The web server's account: no home, no login; abox-web.service runs as it. It reads agentd's files through the service
// account's group, given in the unit, never in /etc/group, and alone reaches the admin helper's socket.
const (
	WebSuffix = "-web"
	// WebMarker is the GECOS comment that marks the web account; it contains neither other marker.
	WebMarker   = "abox-web-account"
	WebHome     = "/nonexistent"
	WebUserEnv  = "ABOX_WEB_USER"
	WebGroupEnv = "ABOX_WEB_GROUP"
	WebUIDEnv   = "ABOX_WEB_UID_NUM"
)

type WebAccount struct {
	User, Group, UID string
}

// WebAccountOf resolves ABOX_WEB_USER (else NAME-web), then ABOX_WEB_* (test build only) or lookup.
func WebAccountOf(p Paths, getenv func(string) string, lookup AccountLookup) WebAccount {
	a := accountNamed(p, strings.TrimSpace(testhooks.Getenv(getenv, WebUserEnv)), WebSuffix, getenv, lookup, WebGroupEnv, WebUIDEnv, "")
	return WebAccount{User: a.User, Group: a.Group, UID: a.UID}
}

// WebStateDir is the web server's own directory (StateDirectory=abox-web, owned by the web account, 0700).
func WebStateDir(p Paths) string { return p.Root + "/var/lib/abox-web" }

// What the web account reads through the service group: agentd's state and trails, status, ledger; nothing else.
const (
	WebReadDirMode  = 0o750
	WebReadFileMode = 0o640
)

func WebReadDirs(p Paths) []string {
	return []string{AgentdStateDir(p), AgentdStateFile(p, "trails")}
}

func WebShares(p Paths, path string) bool {
	dirs := WebReadDirs(p)
	state, trails := dirs[0], dirs[1]
	switch path {
	case state, trails, state + "/status.json", state + "/runs.jsonl":
		return true
	}
	name, ok := strings.CutPrefix(path, trails+"/")
	return ok && !strings.Contains(name, "/") && WebTrailFile(name)
}

func WebTrailFile(name string) bool {
	return strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".diff")
}

// OwnedRows: ManifestRows with the web account's overrides and the outside catalog, so install and doctor agree.
func OwnedRows(p Paths, phase2 bool, logGroup string) []ManifestRow {
	rows := ManifestRows(p, phase2, logGroup)
	read := map[string]bool{}
	for _, dir := range WebReadDirs(p) {
		read[dir] = true
	}
	for i, row := range rows {
		if read[row.Path] {
			rows[i].Mode = WebReadDirMode
		}
	}
	return append(rows, ManifestRow{OutsideCatalog(p), "root", "root", OutsideCatalogMode})
}
