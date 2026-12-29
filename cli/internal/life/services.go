package life

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

type Services struct {
	Ctx   context.Context
	S     sys.Session
	P     box.Paths
	Box   *apply.Box
	Inst  *sys.InstanceFile
	Test  bool
	Src   string
	Sleep func(time.Duration)
	// Stop is done once INT, TERM or HUP came: the waits end at once.
	Stop context.Context
	// Progress is the install's: each part runs as a wait under the install's step (its words on the spinner, no line).
	Progress StepProgress
}

func (v *Services) stopped() bool { return v.Stop != nil && v.Stop.Err() != nil }

func (v *Services) ctx() context.Context {
	if v.Ctx != nil {
		return v.Ctx
	}
	return context.Background()
}

func (v *Services) sleep(d time.Duration) {
	if v.Sleep != nil {
		v.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (v *Services) installRoot(name string) error {
	data, err := v.S.FS.ReadFile(filepath.Join(v.Src, "bin", name))
	if err != nil {
		return fmt.Errorf("could not stage %s", filepath.Join(v.P.Bin, name))
	}
	return v.Box.WriteRoot(filepath.Join(v.P.Bin, name), data, 0o755)
}

const activatingFor = 30 * time.Second

func (v *Services) isActive(unit string) error {
	for waited := time.Duration(0); ; waited += time.Second {
		res, err := v.S.Runner.Run(v.ctx(), sys.Cmd{Name: "systemctl", Args: []string{"is-active", unit}, Stderr: v.S.Err, Timeout: sys.TimeoutSystemctl})
		if err != nil {
			return fmt.Errorf("systemctl is-active %s: %w", unit, err)
		}
		state := strings.TrimSpace(string(res.Stdout))
		if state == "activating" && waited < activatingFor {
			v.sleep(time.Second)
			continue
		}
		_, _ = v.S.Out.Write(res.Stdout)
		if !res.OK() {
			return fmt.Errorf("%s is %s", unit, state)
		}
		return nil
	}
}

func (v *Services) steps() Steps {
	s := Steps{Out: v.Box.S.Out, Now: v.Box.S.Now}
	if v.Progress != nil {
		s.Progress = parts{v.Progress}
	}
	return s
}

// parts is a step's progress for its parts: each shows its words on the spinner while it runs and leaves no line, a
// failed one too (the step's own line says how it went).
type parts struct{ p StepProgress }

func (w parts) Start(words string) func(bool, string) {
	end := w.p.Start(words)
	return func(ok bool, _ string) { end(ok, "") }
}

// Agentd installs the agents' wrappers and units, the kill switch and the accounts' linger, then starts the daemon.
func (v *Services) Agentd() error {
	return v.steps().Run([]Step{
		{Title: "agent wrappers and units", Line: "Agent wrappers and units", Wait: true, Do: v.agentUnits, NoDone: true},
		{Title: "control directory and standby file", Line: "The standby file", Wait: true, Do: v.killSwitch, NoDone: true},
		{Title: "linger so user services survive logout", Line: "Linger for the accounts' services", Wait: true, Do: v.linger,
			NoDone: true},
		{Title: "enable the daemon", Line: "Starting agentd", Wait: true, Do: v.enable},
	}).Err
}

func (v *Services) agentUnits() error {
	if err := v.Box.ManifestInstall(true); err != nil {
		return err
	}
	for _, name := range []string{"agentd-wrapper", "workspace-helper"} {
		if err := v.installRoot(name); err != nil {
			return err
		}
	}
	if err := v.providerView(); err != nil {
		return err
	}
	if err := v.Box.InstallAgentUnits(); err != nil {
		return err
	}
	// the git gateway and the scratch cleanup after the person's account (Install.accounts), on every install and upgrade
	if err := v.Box.ConvergeGateway(); err != nil {
		return err
	}
	return v.Box.ConvergeScratch()
}

func (v *Services) killSwitch() error {
	standby := filepath.Join(v.P.Etc, "STANDBY")
	if !fileIn(v.S.FS, standby) {
		if err := v.Box.WriteRoot(standby, nil, 0o644); err != nil {
			return err
		}
		v.Box.Info("created %s (the box is on standby until sudo abox standby off)", standby)
	} else {
		if err := v.S.FS.Chmod(standby, 0o644); err != nil {
			return err
		}
		if v.Box.Owners {
			if err := v.S.FS.Lchown(standby, 0, 0); err != nil {
				return err
			}
		}
		v.Box.Info("standby file present: %s", standby)
	}
	return nil
}

func (v *Services) linger() error {
	if res, err := v.S.Runner.Run(v.ctx(), sys.Cmd{Name: "loginctl", Args: []string{"enable-linger", v.P.User}, Stdout: v.S.Out,
		Stderr: v.S.Err, Timeout: sys.TimeoutTool}); err != nil || !res.OK() {
		return fmt.Errorf("loginctl enable-linger %s failed", v.P.User)
	}
	v.Box.Info("linger enabled for %s", v.P.User)
	// enable-linger normally starts the user manager, but on a freshly created account it can lag: start it and wait
	// for its bus before `systemctl --user` runs
	if !v.Test {
		if err := sys.Systemctl(v.ctx(), v.S.Runner, "start", "user@"+v.P.UID+".service"); err != nil {
			v.Box.Warn("%v", err)
		}
		bus := "/run/user/" + v.P.UID + "/bus"
		up := func() bool { info, err := v.S.FS.Stat(bus); return err == nil && info.Mode()&fs.ModeSocket != 0 }
		for i := 0; i < 20 && !up() && !v.stopped(); i++ {
			v.sleep(500 * time.Millisecond)
		}
		if v.stopped() {
			return sys.ErrInterrupted
		}
		if !up() {
			v.Box.Warn("the user manager bus for %s is not ready. Its user units may start only after %s logs in again", v.P.User, v.P.User)
		}
	}
	agents := v.Box.Agents()
	// the wall first: enable-linger starts the agents' manager
	if err := v.wallUserManager(agents); err != nil {
		return err
	}
	if res, err := v.S.Runner.Run(v.ctx(), sys.Cmd{Name: "loginctl", Args: []string{"enable-linger", agents.User}, Stdout: v.S.Out,
		Stderr: v.S.Err, Timeout: sys.TimeoutTool}); err != nil || !res.OK() {
		return fmt.Errorf("loginctl enable-linger %s failed", agents.User)
	}
	v.Box.Info("linger enabled for %s", agents.User)
	if !v.Test && agents.UID != "" {
		if err := sys.Systemctl(v.ctx(), v.S.Runner, "start", "user@"+agents.UID+".service"); err != nil {
			v.Box.Warn("%v", err)
		}
		bus := "/run/user/" + agents.UID + "/bus"
		up := func() bool { info, err := v.S.FS.Stat(bus); return err == nil && info.Mode()&fs.ModeSocket != 0 }
		for i := 0; i < 20 && !up() && !v.stopped(); i++ {
			v.sleep(500 * time.Millisecond)
		}
		if v.stopped() {
			return sys.ErrInterrupted
		}
		if !up() {
			v.Box.Warn("the user manager bus for %s is not ready. Its user units may start only after %s logs in again", agents.User, agents.User)
		}
	}
	return nil
}

// wallUserManager writes the agents' user manager's drop-in (apply.Box.WallUserManager) before linger starts it. A
// manager that runs already (an upgrade) restarts under it, its user services with it: when the drop-in's text changed
// (the write is the proof, whatever the clocks say), else when systemd says it lacks the wall
// (apply.AskUserManager: it started before the write, a restart that failed included). An answer that
// cannot say restarts nothing and warns.
func (v *Services) wallUserManager(agents box.AgentAccount) error {
	changed, err := v.Box.WallUserManager()
	if err != nil {
		return err
	}
	if changed {
		v.Box.Info("%s's user manager sees no harness's own files: %s", agents.User, apply.UserWallDropIn(v.P, agents.UID))
	}
	if v.Test || agents.UID == "" {
		return nil
	}
	reloaded := false
	if changed {
		if err := v.Box.ReloadSystemd(); err != nil {
			return err
		}
		reloaded = true
	}
	unit := "user@" + agents.UID + ".service"
	m := apply.AskUserManager(v.ctx(), v.S.Runner, v.S.FS, v.P, agents.UID)
	why := m.Lag
	if changed && m.Active {
		why = "its drop-in changed"
	}
	if why == "" {
		if m.Unknown != "" {
			v.Box.Warn("could not tell whether %s runs with its drop-in's wall (%s), so it was not restarted. abox doctor asks again; sudo systemctl restart %s restarts it", unit, m.Unknown, unit)
		}
		return nil
	}
	if !reloaded {
		if err := v.Box.ReloadSystemd(); err != nil {
			return err
		}
	}
	if err := sys.Systemctl(v.ctx(), v.S.Runner, "restart", unit); err != nil {
		v.Box.Warn("%v. Until the box restarts, or the next upgrade restarts the manager, %s's user services may still see each harness's own files", err, agents.User)
		return nil
	}
	v.Box.Info("restarted %s (%s), so it sees no harness's own files: %s's user services restarted with it, and the containers they ran stopped", unit, why, agents.User)
	return nil
}

// enable starts agentd; the harness's unit is its extension's (agentd waits for its socket).
func (v *Services) enable() error {
	if err := v.Box.ReloadSystemd(); err != nil {
		return err
	}
	return v.start("abox-agentd.service")
}

// start enables, restarts and waits for unit, recording what it started with.
func (v *Services) start(unit string) error {
	if err := v.Box.Enable(unit, false); err != nil {
		return err
	}
	if err := sys.Systemctl(v.ctx(), v.S.Runner, "restart", unit); err != nil {
		return err
	}
	if err := v.isActive(unit); err != nil {
		return err
	}
	v.Box.RecordCoreUnit(unit)
	return nil
}

func (v *Services) webEnabled() bool {
	data, err := v.S.FS.ReadFile(v.P.Instance)
	if err != nil {
		return true
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return true
	}
	return in.WebEnabled()
}

func (v *Services) webAnswers(limit int) bool {
	url := "http://127.0.0.1:" + strconv.Itoa(v.P.WebPort) + "/healthz"
	for i := 0; i < limit*2 && !v.stopped(); i++ {
		res, err := v.S.Web().Do(v.ctx(), sys.HTTPRequest{URL: url, Timeout: 2 * time.Second})
		if err == nil && res.OK() {
			return true
		}
		v.sleep(500 * time.Millisecond)
	}
	return false
}

// Web: a unit that will not start is a warning, never a reason to stop an install; an admin who turned the UI off
// (`abox web disable`) is respected by upgrades.
func (v *Services) Web() error {
	return v.steps().Run([]Step{{Title: "web UI", Line: "Starting the web UI", Wait: true, Do: v.web}}).Err
}

func (v *Services) web() error {
	if err := v.Box.ManifestInstall(true); err != nil {
		return err
	}
	if _, err := v.Box.WebReadModes(); err != nil {
		return err
	}
	if _, _, err := v.Box.WebTighten(); err != nil {
		v.Box.Warn("%v. Run sudo abox doctor --fix to try again", err)
	}
	if err := v.installRoot("web-wrapper"); err != nil {
		return err
	}
	if err := v.Box.InstallWebUnit(); err != nil {
		return err
	}
	if err := v.Box.InstallAdminHelper(); err != nil {
		return err
	}
	if err := v.Box.ReloadSystemd(); err != nil {
		return err
	}
	port := strconv.Itoa(v.P.WebPort)
	if !v.webEnabled() {
		// left as the admin left it: not started, not enabled
		v.Box.Disable(box.WebSocketUnit, box.WebUnit)
		v.Box.Info("the web UI is installed but turned off. Turn it on with sudo abox web enable")
	} else {
		if err := v.Inst.Edit(func(in *box.Instance) error { in.SetWebEnabled(true); return nil }); err != nil {
			return err
		}
		started := v.Box.Enable(box.WebUnit, false) == nil && sys.Systemctl(v.ctx(), v.S.Runner, "restart", "abox-web.service") == nil
		if started {
			v.Box.RecordCoreUnit(box.WebUnit)
		}
		switch {
		case v.stopped():
			return sys.ErrInterrupted
		case !started:
			v.Box.Warn("abox-web.service could not be started. Read sudo journalctl -u abox-web.service, then run sudo abox doctor --fix")
		case v.webAnswers(20):
			if held, why := sys.WebSocketHolds(v.ctx(), v.S.Runner, v.P.WebPort); !held {
				v.Box.Warn("127.0.0.1:%s answers, but not through %s (%s). Another process may hold the port. Run sudo abox doctor after the install", port, box.WebSocketUnit, why)
			} else {
				v.Box.Info("the web UI is listening on 127.0.0.1:%s. Get a login link with sudo abox web", port)
			}
		case v.stopped():
			return sys.ErrInterrupted
		default:
			v.Box.Warn("abox-web.service is not answering on 127.0.0.1:%s yet. Run sudo abox doctor after the install", port)
		}
	}
	return nil
}
