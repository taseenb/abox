package apply

import (
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// asAccount runs a command as that account in its home with its environment, in a session of its own: the account's
// code has no controlling terminal to push input into root's (TIOCSTI), and a timeout or Ctrl-C ends the whole session.
func (b *Box) asAccount(user, uid, home string, stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	return b.asAccountFor(0, user, uid, home, stdout, stderr, args...)
}

func (b *Box) asAccountFor(timeout time.Duration, user, uid, home string, stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	cwd := home
	if !b.isDir(cwd) {
		cwd = "/"
	}
	vars := []string{"HOME=" + home, "USER=" + user, "LOGNAME=" + user, "SHELL=/bin/sh"}
	if testhooks.Test(b.S.Getenv) {
		path := b.P.Tree + "/node/current/bin:" + b.S.Getenv("PATH")
		if t := testhooks.Getenv(b.S.Getenv, "ABOX_TEST_PATH"); t != "" {
			path = t + ":" + path
		}
		return b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "env", Args: append(append(vars, "PATH="+path), args...), Dir: cwd,
			Stdout: stdout, Stderr: stderr, NewSession: true, Timeout: timeout})
	}
	if uid == "" {
		return sys.Result{}, fmt.Errorf("user %s does not exist", user)
	}
	vars = append(vars, "PATH="+b.P.Bin+":"+b.P.Tree+"/node/current/bin:/usr/local/bin:/usr/bin:/bin")
	runtime := "/run/user/" + uid
	if b.isDir(runtime) {
		vars = append(vars, "XDG_RUNTIME_DIR="+runtime, "DBUS_SESSION_BUS_ADDRESS=unix:path="+runtime+"/bus")
	}
	argv := append([]string{"-u", user, "--", "env"}, vars...)
	argv = append(argv, "sh", "-c", `cd "$1" || exit 1; shift; exec "$@"`, "sh", cwd)
	// the account can read its processes' environment, and root's own may hold a token
	return b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "runuser", Args: append(argv, args...), EmptyEnv: true, Env: []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"},
		Stdout: stdout, Stderr: stderr, NewSession: true, Timeout: timeout})
}

func (b *Box) AsAgents(stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	a := b.Agents()
	return b.asAccount(a.User, a.UID, a.Home, stdout, stderr, args...)
}

// AsAgentsFor is AsAgents bounded by timeout.
func (b *Box) AsAgentsFor(timeout time.Duration, stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	a := b.Agents()
	return b.asAccountFor(timeout, a.User, a.UID, a.Home, stdout, stderr, args...)
}

// AsAgentsWalled is AsAgentsFor through a transient unit of its own (systemd-run --wait --pipe) behind wall, a unit's
// sandbox lines: what the agents' account runs for the box, outside any harness's unit, is denied the
// harnesses' own files as their units are. group: the unit's primary group, the agents' supplementary ("": the
// agents'). timeout bounds the unit (RuntimeMaxSec=) and the wait for it. A test box runs it as AsAgentsFor (no
// systemd), wall never asked.
func (b *Box) AsAgentsWalled(timeout time.Duration, group string, wall func() []string, stdout, stderr io.Writer, args ...string) (sys.Result, error) {
	if testhooks.Test(b.S.Getenv) {
		return b.AsAgentsFor(timeout, stdout, stderr, args...)
	}
	a := b.Agents()
	if a.UID == "" {
		return sys.Result{}, fmt.Errorf("user %s does not exist", a.User)
	}
	cwd := a.Home
	if !b.isDir(cwd) {
		cwd = "/"
	}
	gid := a.Group
	if group != "" {
		gid = group
	}
	argv := []string{"--quiet", "--collect", "--wait", "--pipe", "--service-type=exec", "--uid=" + a.User, "--gid=" + gid,
		"--working-directory=" + cwd, "-p", fmt.Sprintf("RuntimeMaxSec=%d", int(timeout/time.Second)), "-p", "NoNewPrivileges=yes",
		// another harness's processes out of sight, as from a harness's unit
		"-p", "ProtectProc=invisible"}
	if group != "" {
		argv = append(argv, "-p", "SupplementaryGroups="+a.Group)
	}
	for _, v := range []string{"HOME=" + a.Home, "USER=" + a.User, "LOGNAME=" + a.User, "SHELL=/bin/sh",
		"PATH=" + b.P.Bin + ":" + b.P.Tree + "/node/current/bin:/usr/local/bin:/usr/bin:/bin"} {
		argv = append(argv, "--setenv="+v)
	}
	for _, l := range wall() {
		argv = append(argv, "-p", l)
	}
	argv = append(append(argv, "--"), args...)
	// the unit's own bound ends it; the wait gets a little more, for systemd-run to say so
	return b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "systemd-run", Args: argv, Stdout: stdout, Stderr: stderr, NewSession: true,
		Timeout: timeout + 10*time.Second})
}

func (b *Box) asAgentsOK(stdout, stderr io.Writer, args ...string) bool {
	res, err := b.AsAgents(stdout, stderr, args...)
	return err == nil && res.OK()
}

// agentsTree is ~AGENTS/workspace/<slug with __ for each />.
func (b *Box) agentsTree(slug string) string {
	return b.Agents().TreeOf(slug)
}
