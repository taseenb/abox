package box

import (
	"path/filepath"
	"strconv"
)

// The person's harness server: the harness's own server as the person's account (its manifest's
// session.server), a transient unit started by a session, on 127.0.0.1 beside the agents' (49380), the web (49381), the
// secrets proxy (49382) and the gateway (49383). Its unit, credential and password folder are named from the harness's
// id.
const (
	DevHarnessPort = 49384
	// DevUnitPrefix names every unit of the person's account: removing the account stops abox-dev-* first.
	DevUnitPrefix = "abox-dev-"
	// DevSessionConfigDir is the session folder in the harness's config folder (the render writes it there): the
	// person's session's config folder.
	DevSessionConfigDir = "session"
)

// DevServerUnit is the person's server of harness id.
func DevServerUnit(id string) string { return DevUnitPrefix + id + ".service" }

// DevServerPasswordCredential is the password's credential name in both units (LoadCredential=).
func DevServerPasswordCredential(id string) string { return id + "_server_password" }

// DevHarnessAddr is the person's server's listening address.
func DevHarnessAddr() string { return "127.0.0.1:" + strconv.Itoa(DevHarnessPort) }

// DevHarnessURL is the person's server's URL, the TUI's --server.
func DevHarnessURL() string { return "http://" + DevHarnessAddr() }

// DevPasswordDir is root's folder (0700) of the server's password, made again at each boot.
func DevPasswordDir(p Paths, id string) string { return p.Root + "/run/abox/dev-" + id }

// SessionsDir holds one file per open session of the person, for the web account alone. It is in /run, so a boot clears it.
func SessionsDir(root string) string { return root + "/run/abox-sessions" }

// DevPasswordFile is the server's password (0600 root): 32 random bytes in hex, loaded by both units.
func DevPasswordFile(p Paths, id string) string {
	return filepath.Join(DevPasswordDir(p, id), "password")
}
