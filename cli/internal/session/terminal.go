package session

import (
	"github.com/taseenb/abox/cli/internal/box"
)

// Term is the person's terminal as their client sees it: TERM, COLORTERM and LANG (each may be empty).
type Term struct {
	Term, ColorTerm, Lang string
}

// Command is a session's TUI: systemd-run and its argv, run on the person's terminal (--pty). It holds no secret.
type Command struct {
	Name string
	Args []string
	// Unit is the TUI's unit, whose presence the opener tells (presence.go).
	Unit string
}

// TUISpec is what the TUI runs with: the harness's manifest's session block (tui, bind, key), resolved for the box.
type TUISpec struct {
	// ID is the harness's id (its unit's name, TUIUnit).
	ID  string
	Dev box.DevAccount
	// AgentsHome and AdminHome are hidden from the unit (Sandbox), and Hidden, the other harnesses' paths in Dev's home.
	AgentsHome, AdminHome string
	Hidden                []string
	// Root: the box's root, "" on a box (the credentials' wall is under it: box.CredentialsWall).
	Root string
	// Wrapper is the extension's TUI program (tui.run).
	Wrapper string
	// Environ is ext.DevEnviron's: HOME, USER, PATH and the extensions' environment for the person, then ABOX_TREE (the
	// opener's, the one line every harness's unit gets: TUI and server).
	Environ []string
	// FolderArg: the folder is also the program's last argument (tui.folder_arg); Env is tui.env, its placeholders
	// filled, after the core's.
	FolderArg bool
	Env       []string
	// Bind is SOURCE:/etc/NAME, the harness's session folder bound read-only (the folder, never a file: a file's bind
	// leaves an empty file on the host); empty without one.
	Bind string
	// Key is the box's sealed key for the block's provider (from the store); nil without one, where the person signs
	// in in the TUI.
	Key *box.CredentialPair
}

// TUI is the TUI's command: the harness's program as the person's account in its sandbox, in folder (its working
// directory) with the person's args, attached to the person's server (srv, nil without one) whose password is loaded as
// a credential and exported by the wrapper. The sealed key, when the box has one, is loaded the same way: never in the
// argv.
func TUI(srv *Server, s TUISpec, folder string, args []string, term Term) Command {
	unit := TUIUnit(s.ID)
	argv := []string{"--unit=" + unit, "--pty", "--quiet", "--collect", "--uid=" + s.Dev.User,
		"--gid=" + s.Dev.Group, "--working-directory=" + folder}
	props := append(Sandbox(s.Dev, s.AgentsHome, s.AdminHome, s.Hidden), box.CredentialsWall(s.Root, unit)...)
	props = append(props, forget(s.Root, unit))
	if srv != nil {
		props = append(props, "LoadCredential="+srv.Credential+":"+srv.PasswordPath)
	}
	if s.Bind != "" {
		props = append(props, "BindReadOnlyPaths="+s.Bind)
	}
	if s.Key != nil {
		props = append(props, "LoadCredentialEncrypted="+s.Key.Name+":"+s.Key.File)
	}
	argv = append(argv, properties(props)...)
	env := devEnv(s.Environ, s.Dev)
	if srv != nil {
		env = append(env, "ABOX_DEV_SERVER_URL="+srv.URL)
	}
	env = append(env, s.Env...)
	for _, kv := range [][2]string{{"TERM", term.Term}, {"COLORTERM", term.ColorTerm}, {"LANG", term.Lang}} {
		if kv[1] != "" {
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	argv = append(argv, environment(env)...)
	argv = append(argv, "--", s.Wrapper)
	argv = append(argv, args...)
	if s.FolderArg {
		argv = append(argv, folder)
	}
	return Command{Name: "systemd-run", Args: argv, Unit: unit}
}
