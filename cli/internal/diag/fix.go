package diag

import (
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The doctor's --fix: the safe repair before the checks. The core's units are settled by apply.Box.SettleCore (a
// restart waits for no run); an extension's units are its engine's.

const (
	agentdUnit = "abox-agentd.service"
	webUnit    = "abox-web.service"
)

// Repairs shows the repair's steps (a command's flow.Progress): a step's line (✓ or ✗) when it ends, a warning's.
type Repairs interface {
	Start(words string) (end func(ok bool, words string))
	Warn(words string)
}

// Repair is where the repair says what it does: Steps a line per repair ("Fixed: …", "Could not fix: …"; nil: none),
// Details its log, Warn its warnings.
type Repair struct {
	Steps   Repairs
	Details io.Writer
	Warn    io.Writer
}

// step runs fn as a repair's step (fn alone without Steps): said is its line, "" none (nothing to fix).
func (r Repair) step(words string, fn func() (ok bool, said string)) bool {
	if r.Steps == nil {
		ok, _ := fn()
		return ok
	}
	end := r.Steps.Start(words)
	ok, said := fn()
	end(ok, said)
	return ok
}

func (r Repair) warn(format string, args ...any) {
	fmt.Fprintf(r.Warn, "abox: warning: "+format+"\n", args...)
}

// Fix fails only where a directory of the service account's home cannot be prepared; each other repair that fails is
// a warning and its ✗ line.
func (d *Doctor) Fix(r Repair) error {
	defer d.forget()
	quiet := d.quietBox()
	phase2 := d.phase2()
	before := quiet.CoreBefore()

	var err error
	r.step("Applying the ownership manifest", func() (bool, string) {
		err = quiet.ManifestApply(phase2, d.logGroup(), func(path string, err error) {
			r.warn("could not converge %s: %v", path, err)
		})
		if err != nil {
			return false, "Could not fix: ownership and modes"
		}
		fmt.Fprintf(r.Details, "   ownership manifest applied\n")
		return true, "Fixed: ownership and modes"
	})
	if err != nil {
		return err
	}
	r.step("Closing the service home to the web account", func() (bool, string) {
		ok := true
		if _, err := quiet.WebReadModes(); err != nil {
			r.warn("%v", err)
			ok = false
		}
		// and nothing else of the service home: what an older box left readable loses its group and other access
		n, cut, err := quiet.WebTighten()
		switch {
		case err != nil:
			r.warn("%v", err)
			ok = false
		case cut:
			r.warn("the walk of %s stopped before the end. Run sudo abox doctor --fix again", d.p.Home)
		}
		switch {
		case !ok:
			return false, "Could not fix: the web account's access to " + d.p.Home
		case n > 0:
			fmt.Fprintf(r.Details, "   took the web account's access away from %d path(s) of %s that agentd does not share\n", n, d.p.Home)
			return true, fmt.Sprintf("Fixed: the web account's access to %d path(s) of %s", n, d.p.Home)
		}
		return true, ""
	})
	if phase2 {
		r.step("Loading the firewall", func() (bool, string) {
			if d.firewallFault() == "" {
				return true, ""
			}
			if err := quiet.ConvergeFirewall(); err != nil {
				r.warn("%v", err)
				return false, "Could not fix: the firewall"
			}
			return true, "Fixed: the firewall"
		})
	}
	if phase2 && isRegular(d.s.FS, d.p.ConfigDeployed) {
		r.step("Rendering the units and the harness's configuration", func() (bool, string) {
			ok := true
			_ = quiet.InstallServiceUnits()
			if quiet.ConvergeHarnessFiles(d.p.ConfigDeployed) != nil {
				r.warn("could not re-render the harness's configuration")
				ok = false
			}
			// a harness's skills_link, root's link to the skills store
			if err := quiet.LinkHarnessSkills(); err != nil {
				r.warn("%v", err)
				ok = false
			}
			if !ok {
				return false, "Could not fix: the units and the harness's configuration"
			}
			return true, "Fixed: the units and the harness's configuration"
		})
	}
	if m := d.manifestInfo(); m.exists && m.valid {
		if user := m.in.Account.Name; user != "" {
			if entry, exists := sys.LookupPasswd(d.ctx, d.s.Runner, user); exists && !strings.Contains(entry.GECOS, d.p.Marker) {
				r.warn("account %s lost its marker. abox does not repair an ownership marker automatically", user)
			}
		}
	}
	r.step("Settling the units", func() (bool, string) {
		return d.settle(r, quiet, before)
	})
	if phase2 {
		d.releaseStrays(r)
	}
	fmt.Fprintf(r.Details, "   the repair finished. Checking again\n")
	return nil
}

// settle enables the units and restarts what is not running or what the repair changed: its line.
func (d *Doctor) settle(r Repair, quiet *apply.Box, before map[string]map[string]string) (bool, string) {
	ok := true
	systemctl := func(args ...string) {
		if err := sys.Systemctl(d.ctx, d.s.Runner, args...); err != nil {
			r.warn("%v", err)
			ok = false
		}
	}
	systemctl("daemon-reload")
	// a web UI turned off on purpose stays off: not enabled, not restarted
	webOn := d.webEnabled()
	units := append(apply.HarnessUnitsAt(d.s.FS, d.p), agentdUnit, webUnit)
	for _, unit := range units {
		// a harness's service starts on use: its socket is the converge's (never enabled itself)
		if !quiet.UnitInstalled(unit) || (unit == webUnit && !webOn) || apply.StartsOnUse(d.s.FS, d.p, unit) {
			continue
		}
		systemctl("enable", unit)
	}
	// its sockets are what start it: each one down or not enabled is enabled and started
	var started []string
	for _, unit := range apply.HarnessUnitsAt(d.s.FS, d.p) {
		for _, socket := range apply.OnUseSocketsAt(d.s.FS, d.p, unit) {
			if st := sys.UnitStates(d.ctx, d.s.Runner, socket)[0]; !st.IsActive() || st.Enabled != "enabled" {
				systemctl("enable", "--now", socket)
				started = append(started, socket)
			}
		}
	}
	// the server goes first (agentd follows it); a repair restarts at once, runs or not: a restart owed for later is done
	force, skip := map[string]string{}, map[string]bool{}
	for _, unit := range units {
		switch {
		case unit == webUnit && !webOn:
			skip[unit] = true
		case quiet.UnitInstalled(unit) && !apply.StartsOnUse(d.s.FS, d.p, unit) && sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", unit) != nil:
			force[unit] = "inactive"
		case unit == agentdUnit && quiet.UnitInstalled(unit) && d.daemonHung():
			force[unit] = "hung"
		}
	}
	if _, err := quiet.SettleCore(apply.CoreSettle{Before: before, Repair: true, Force: force, Skip: skip}); err != nil {
		r.warn("%v", err)
		ok = false
	}
	switch {
	case !ok:
		return false, "Could not fix: the units"
	case len(quiet.Restarted)+len(quiet.Reloaded) > 0:
		return true, "Fixed: the units · " + apply.UnitWords(quiet.Restarted, quiet.Reloaded) + startedWords(started, "; ")
	case len(started) > 0:
		return true, "Fixed: the units · " + startedWords(started, "")
	}
	return true, ""
}

func (d *Doctor) quietBox() *apply.Box {
	s := d.s
	s.Out, s.Err = io.Discard, io.Discard
	b := apply.New(d.ctx, s, d.p, d.root)
	b.ProbeProgram = d.opt.ProbeProgram
	return b
}

// daemonHung: the heartbeat is older than the doctor's own window (900 s during a run, 1800 s idle).
func (d *Doctor) daemonHung() bool {
	if isRegular(d.s.FS, d.p.Paused) {
		return false
	}
	st := d.statusInfo()
	if !st.exists {
		return false
	}
	state, age := agentdBeat(st.doc, d.s.Now().Unix())
	switch {
	case state == "running":
		return age > 900
	case state == "idle":
		return age > 1800
	}
	return false
}

func (d *Doctor) forget() {
	d.manifestRead, d.manifest = false, manifestState{}
	d.deployedRead, d.deployed = false, deployedState{}
	d.statusRead, d.status = false, statusState{}
}
