package sys

import "strings"

// Transient is a `systemd-run --wait --pipe --collect` unit; only what it lists is in it (an environment from nothing).
type Transient struct {
	Unit       string
	UID, GID   string
	Properties []string
	// Setenv: none of them may be a secret: they are in the argv.
	Setenv []string
	Exec   []string
}

// TransientUMask is a transient unit's umask unless UMask= is set: systemd's 0022 would leave files readable by others.
const TransientUMask = "UMask=0077"

func TransientArgs(t Transient) []string {
	args := []string{"--wait", "--pipe", "--collect", "--quiet"}
	if t.Unit != "" {
		args = append(args, "--unit="+t.Unit)
	}
	if t.UID != "" {
		args = append(args, "--uid="+t.UID)
	}
	if t.GID != "" {
		args = append(args, "--gid="+t.GID)
	}
	umask := false
	for _, p := range t.Properties {
		args = append(args, "--property="+p)
		umask = umask || strings.HasPrefix(p, "UMask=")
	}
	if !umask {
		args = append(args, "--property="+TransientUMask)
	}
	for _, kv := range t.Setenv {
		args = append(args, "--setenv="+kv)
	}
	return append(args, t.Exec...)
}
