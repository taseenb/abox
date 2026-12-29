// Package session runs the person's harness sessions on the box, as the harness manifest's session
// block says: the person's harness server, a transient unit as the person's account (server.go), and the
// TUI's command, run on the terminal under `systemd-run --pty` (terminal.go). Both run in the person's sandbox (Sandbox).
// The server's password lives in a root-only file under /run and reaches each unit through LoadCredential=: never an
// argument, a log line or an error.
package session

import "github.com/taseenb/abox/cli/internal/box"

// Sandbox is the person's units' sandbox as systemd properties: a read-only system, the person's home writable, the
// agents' and the admin's homes hidden, and hidden, the other harnesses' own paths in the person's home; no new
// privileges and no capabilities, the agents' address families.
func Sandbox(dev box.DevAccount, agentsHome, adminHome string, hidden []string) []string {
	out := []string{"ProtectSystem=strict", "ProtectHome=read-only", "ReadWritePaths=" + dev.Home,
		"InaccessiblePaths=-" + agentsHome, "InaccessiblePaths=-" + adminHome}
	for _, p := range hidden {
		out = append(out, "InaccessiblePaths=-"+p)
	}
	return append(out, "NoNewPrivileges=yes", "PrivateTmp=yes", "PrivateDevices=yes",
		"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectControlGroups=yes", "ProtectProc=invisible",
		"RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictNamespaces=yes",
		"SystemCallArchitectures=native", "CapabilityBoundingSet=", "AmbientCapabilities=", "RemoveIPC=yes",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK")
}

// properties: each property as `-p P` of systemd-run.
func properties(props []string) []string {
	out := make([]string, 0, 2*len(props))
	for _, p := range props {
		out = append(out, "-p", p)
	}
	return out
}

// environment: each KEY=VALUE as `-E KEY=VALUE` of systemd-run.
func environment(env []string) []string {
	out := make([]string, 0, 2*len(env))
	for _, kv := range env {
		out = append(out, "-E", kv)
	}
	return out
}
