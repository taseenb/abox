package diag

import (
	"encoding/json"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The checks of a wired box (box.Phase2Present), read-only.

func (d *Doctor) runPhase2() {
	d.checkPackagedUnits()
	d.checkDeclared()
	d.checkUnits()
	d.checkWorkspaceHelper()
	d.checkAdminHelper()
	d.checkTrees()
	d.checkSecretsProxy()
	d.checkSecretValues()
	d.checkBackup()
	d.checkServer()
	d.checkRestartOwed()
	d.checkWeb()
	d.checkAgentd()
	d.checkCapacity()
	d.checkBudgets()
}

func (d *Doctor) webEnabled() bool { return d.manifestInfo().in.WebEnabled() }

// checkPackagedUnits: each unit an installed extension's packages declare is active.
func (d *Doctor) checkPackagedUnits() {
	units := 0
	if m := d.manifestInfo(); m.exists && m.read {
		records, _ := ext.StateOf(&m.in)
		cat, _ := apply.CatalogWithOutside(d.s.FS, d.p.Tree, d.p)
		for _, id := range records.IDs() {
			man := ext.RecordedOr(records[id], cat[id])
			if !records[id].Settled() || man == nil || man.Packages == nil {
				continue
			}
			for _, unit := range man.Packages.Units {
				units++
				if sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", unit) == nil {
					d.ok("packaged units", unit+" ("+id+"'s packages): active")
				} else {
					d.fail("packaged units", unit+" ("+id+"'s packages) is not active. Run sudo systemctl enable --now "+unit)
				}
			}
		}
	}
	if units == 0 {
		d.ok("packaged units", "not installed (no extension needs one)")
	}
}

func (d *Doctor) checkUnits() {
	// the harness's unit is its extension's (its manifest names it): none is checkHarnessFiles's failure ("no harness")
	// a harness's service starts on use: its sockets are the units that must survive a reboot and listen
	var wanted, onUse []string
	for _, unit := range d.harnessUnits() {
		wanted = append(wanted, unit)
		if sockets := apply.OnUseSocketsAt(d.s.FS, d.p, unit); len(sockets) > 0 {
			onUse, wanted = append(onUse, unit), append(wanted, sockets...)
		}
	}
	wanted = append(wanted, "abox-agentd.service")
	// a web UI the admin turned off is checkWeb's warning, not a missing unit
	if d.webEnabled() {
		wanted = append(wanted, box.WebUnit)
	}
	wanted = append(wanted, box.WorkspaceSocketUnit, box.AdminSocketUnit)
	var missing, present, disabled, inactive, idle []string
	for _, unit := range wanted {
		if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
			missing = append(missing, unit)
			continue
		}
		present = append(present, unit)
	}
	missing = append(append(missing, d.agentdSocketsMissing()...), d.extSliceMissing()...)
	for i, u := range sys.UnitStates(d.ctx, d.s.Runner, present...) {
		unit := present[i]
		// a static unit (no [Install], gone after a reboot) is not enabled: only the state's word is reliable
		enabled := u.Enabled == "enabled" || u.Enabled == "enabled-runtime"
		if !enabled && !slices.Contains(onUse, unit) {
			disabled = append(disabled, unit)
		}
		active := u.IsActive()
		switch {
		case !active && slices.Contains(onUse, unit) && u.Active == "inactive" && d.idle(unit):
			idle = append(idle, unit)
		case !active:
			inactive = append(inactive, unit)
		}
		switch unit {
		case box.WorkspaceSocketUnit:
			d.helperState = &unitState{enabled: enabled, active: active}
		case box.AdminSocketUnit:
			d.adminState = &unitState{enabled: enabled, active: active}
		}
	}
	if len(missing) == 0 {
		d.ok("unit files", "installed (server, daemon, web)")
	} else {
		d.fail("unit files", "missing: "+strings.Join(missing, " "))
	}
	if len(disabled) == 0 {
		d.ok("units enabled", "survive reboot")
	} else {
		d.fail("units enabled", "not enabled: "+strings.Join(disabled, " "))
	}
	if len(inactive) == 0 {
		d.ok("units active", runningWords(idle))
	} else {
		d.fail("units active", "not active: "+strings.Join(inactive, " "))
	}
}

// checkWorkspaceHelper: a socket that is the service account's alone (0600) keeps the agents' account out.
func (d *Doctor) checkWorkspaceHelper() {
	for _, unit := range []string{box.WorkspaceSocketUnit, box.WorkspaceServiceUnit} {
		if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
			d.fail("workspace helper", "missing "+unit+". Run sudo abox doctor --fix")
			return
		}
	}
	st := d.helperState
	if st == nil {
		state := sys.SystemctlWord(d.ctx, d.s.Runner, "is-enabled", box.WorkspaceSocketUnit)
		st = &unitState{enabled: state == "enabled" || state == "enabled-runtime", active: sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", box.WorkspaceSocketUnit) == nil}
	}
	if !st.enabled {
		d.fail("workspace helper", box.WorkspaceSocketUnit+" is not enabled")
		return
	}
	if !st.active {
		d.fail("workspace helper", box.WorkspaceSocketUnit+" is not active")
		return
	}
	if d.test() {
		d.ok("workspace helper", "test mode")
		return
	}
	info, err := d.s.FS.Lstat(box.WorkspaceSocket)
	if err != nil || info.Mode()&fs.ModeSocket == 0 {
		d.fail("workspace helper", box.WorkspaceSocket+" is not a socket")
		return
	}
	uid, _, ok := sys.FileOwner(info)
	owner, ownerOK := sys.UserName(d.ctx, d.s.Runner, strconv.Itoa(uid))
	if !ok || !ownerOK || owner != d.p.User || info.Mode().Perm() != 0o600 {
		d.fail("workspace helper", fmt.Sprintf("%s belongs to %s with mode %04o. Only %s may open it (mode 0600)", box.WorkspaceSocket, owner,
			info.Mode().Perm(), d.p.User))
		return
	}
	d.ok("workspace helper", box.WorkspaceSocket+" ("+d.p.User+" only)")
}

// checkAdminHelper: the socket (0660, root and the web group) is the first gate; the caller-unit check is the second.
func (d *Doctor) checkAdminHelper() {
	for _, unit := range []string{box.AdminSocketUnit, box.AdminServiceUnit} {
		if !isRegular(d.s.FS, filepath.Join(d.p.Systemd, unit)) {
			d.fail("admin helper", "missing "+unit+". Run sudo abox doctor --fix")
			return
		}
	}
	if !hasLine(d.unitLines(filepath.Join(d.p.Systemd, box.AdminServiceUnit)), "MemoryMax="+box.AdminMemoryMax) {
		d.fail("admin helper", box.AdminServiceUnit+" has no memory bound (MemoryMax="+box.AdminMemoryMax+"). Run sudo abox doctor --fix")
		return
	}
	st := d.adminState
	if st == nil {
		state := sys.SystemctlWord(d.ctx, d.s.Runner, "is-enabled", box.AdminSocketUnit)
		st = &unitState{enabled: state == "enabled" || state == "enabled-runtime", active: sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", box.AdminSocketUnit) == nil}
	}
	if !st.enabled {
		d.fail("admin helper", box.AdminSocketUnit+" is not enabled")
		return
	}
	if !st.active {
		d.fail("admin helper", box.AdminSocketUnit+" is not active")
		return
	}
	if d.test() {
		d.ok("admin helper", "test mode")
		return
	}
	info, err := d.s.FS.Lstat(box.AdminSocket)
	if err != nil || info.Mode()&fs.ModeSocket == 0 {
		d.fail("admin helper", box.AdminSocket+" is not a socket")
		return
	}
	web := d.manifestInfo().in.WebAccount.Name
	if web == "" {
		web = d.p.User + box.WebSuffix
	}
	uid, gid, ok := sys.FileOwner(info)
	group, groupOK := sys.GroupName(d.ctx, d.s.Runner, strconv.Itoa(gid))
	entry, webOK := sys.LookupPasswd(d.ctx, d.s.Runner, web)
	if !ok || !groupOK || !webOK || uid != 0 || strconv.Itoa(gid) != entry.GID || info.Mode().Perm() != 0o660 {
		d.fail("admin helper", fmt.Sprintf("%s belongs to uid %d and group %s with mode %04o. It must belong to root and the group %s (mode 0660)",
			box.AdminSocket, uid, group, info.Mode().Perm(), web))
		return
	}
	d.ok("admin helper", box.AdminSocket+" (root and "+group+" only)")
}

// checkBackup: with the nightly backup on, no whole-box archive or one older than 48 hours warns.
func (d *Doctor) checkBackup() {
	if st := d.deployedInfo(); st.ok && !st.cfg.BackupScheduled() {
		d.ok("backup", "the nightly backup is off (backup.scheduled). Run sudo abox backup to take one")
		return
	}
	dir := box.BackupsDir(d.p)
	last := backup.Newest(dir, backup.BoxPrefix)
	info, err := d.s.FS.Lstat(last)
	if last == "" || err != nil {
		d.warn("backup", "no archive in "+dir+" yet. Run sudo abox backup to take one")
		return
	}
	age := max(0, (d.s.Now().Unix()-info.ModTime().Unix())/3600)
	if age > 48 {
		d.warn("backup", fmt.Sprintf("the newest is %dh old: %s. See journalctl -u %s", age, last, box.BackupServiceUnit))
		return
	}
	d.ok("backup", fmt.Sprintf("%s, %dh old", filepath.Base(last), age))
}

// checkRestartOwed: the restarts owed until the runs in flight are done (a row only while one is).
func (d *Doctor) checkRestartOwed() {
	owed, ok := apply.ReadRestartOwed(d.s.FS, d.p)
	if !ok {
		return
	}
	detail := apply.RestartOwedLine(owed.Names(), len(d.statusInfo().doc.Holding())) +
		": new runs wait, and each restarts once none is in flight"
	if sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", box.RestartOwedPathUnit) != nil {
		detail += ". " + box.RestartOwedPathUnit + " is not active. Run sudo abox doctor --fix to start it"
	}
	d.warn("restart owed", detail)
}

func (d *Doctor) checkWeb() {
	unit := filepath.Join(d.p.Systemd, box.WebUnit)
	port := strconv.Itoa(d.p.WebPort)
	if !isRegular(d.s.FS, unit) {
		d.fail("web UI", "missing "+unit+". Run sudo abox doctor --fix")
		return
	}
	if !d.webEnabled() {
		d.warn("web UI", "turned off with abox web disable. Turn it on with sudo abox web enable")
		return
	}
	if index := filepath.Join(d.p.Tree, "web", "index.html"); !isRegular(d.s.FS, index) {
		d.fail("web UI files", index+" is missing. Run sudo abox upgrade to install it")
	}
	lines := d.unitLines(unit)
	if !hasLine(lines, "Environment=ABOX_WEB_PORT="+port) {
		d.fail("web port", unit+" does not set ABOX_WEB_PORT="+port+". Run sudo abox doctor --fix")
	}
	// the unit's port with its drop-ins, as systemd reads them
	served := d.p.WebPort
	vars := map[string]string{}
	for _, data := range box.UnitFiles(d.s.FS, unit) {
		box.UnitEnvironment(vars, data)
	}
	if p, ok := box.WebPort(vars); ok {
		served = p
	}
	// systemd holds the port for the server: without the socket another account could take it while the server is down
	if socket := filepath.Join(d.p.Systemd, box.WebSocketUnit); !isRegular(d.s.FS, socket) {
		d.fail("web port", "missing "+socket+": nothing holds the port while the server is down. Run sudo abox doctor --fix")
	} else if !hasLine(d.unitLines(socket), "ListenStream=127.0.0.1:"+port) {
		d.fail("web port", socket+" does not listen on 127.0.0.1:"+port+". Run sudo abox doctor --fix")
	} else if listens := box.ListenStreams(box.UnitFiles(d.s.FS, socket)); len(listens) != 1 || listens[0] != "127.0.0.1:"+strconv.Itoa(served) {
		said := "no address"
		switch n := len(listens); {
		case n == 1:
			said = listens[0]
		case n > 1:
			said = strings.Join(listens[:n-1], ", ") + " and " + listens[n-1]
		}
		d.fail("web port", fmt.Sprintf("%s serves on port %d, but %s listens on %s. Give both the same port with a drop-in on each. "+
			"The socket's drop-in starts with an empty ListenStream=", unit, served, socket, said))
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "LoadCredential") || strings.HasPrefix(line, "SetCredential") {
			d.fail("web credentials", unit+" loads a credential, but the web UI holds none by design")
			break
		}
	}
	if !hasLine(lines, "IPAddressDeny=any") {
		d.fail("web sandbox", unit+" lost IPAddressDeny=any")
	}

	grants := filepath.Join(d.p.Etc, "web", "grants")
	if info, err := d.s.FS.Stat(grants); err == nil && info.IsDir() {
		if link, err := d.s.FS.Lstat(grants); err == nil && unixMode(link.Mode())&0o027 != 0 {
			d.fail("web grants", fmt.Sprintf("%s is mode %o. It must not be writable by the service or readable by others (0750)", grants, unixMode(link.Mode())))
		} else {
			d.ok("web grants", grants+" is closed to others")
		}
	}

	if d.test() && testhooks.Getenv(d.s.Getenv, "ABOX_TEST_WEB_LIVE") != "1" {
		d.ok("web UI", "unit installed, live probe skipped (test mode)")
	} else {
		d.checkWebLive(served)
	}
	d.checkTrails()

	errs := "0"
	if doc := d.statusInfo().doc; doc != nil {
		errs = or(doc.TrailErrors.String(), "0")
	}
	if positiveInteger(errs) {
		d.warn("trail errors", "agentd counted "+errs+" trail write "+plural(errs, "error")+" since it started, so the web UI may miss steps. See sudo abox journal")
	}
}

func (d *Doctor) checkWebLive(served int) {
	port := strconv.Itoa(served)
	addrs := sys.ListeningOn(d.s.FS, d.p.Root, port)
	var bad []string
	for _, addr := range addrs {
		if addr != "127.0.0.1:"+port {
			bad = append(bad, addr)
		}
	}
	switch {
	case len(bad) > 0:
		d.fail("web bind", "port "+port+" is open on "+strings.Join(bad, " ")+". The web UI must listen on 127.0.0.1 only. Stop that listener and run sudo abox doctor --fix")
	case len(addrs) == 0:
		d.fail("web UI", "nothing is listening on 127.0.0.1:"+port+". Check systemctl status abox-web.service and sudo abox journal -n 50")
	default:
		// the port must be the socket's: any process could answer /healthz on it
		if held, why := sys.WebSocketHolds(d.ctx, d.s.Runner, served); !held {
			d.fail("web UI", "127.0.0.1:"+port+" is open, but not by systemd's "+box.WebSocketUnit+" ("+why+"). Another process may hold it. Check systemctl status "+box.WebSocketUnit+", then run sudo abox doctor --fix")
			return
		}
		if healthy, _ := sys.WebHealth(d.ctx, d.s.Web(), served); healthy {
			d.ok("web UI", "listening on 127.0.0.1:"+port+" only, healthz ok. Run sudo abox web for a login link")
		} else {
			d.fail("web UI", "127.0.0.1:"+port+" is open but /healthz does not answer")
		}
	}
}

func (d *Doctor) checkTrails() {
	maxMB := string(d.deployedConfig().Limits.TrailMaxMB)
	if maxMB == "" {
		maxMB = "1024"
	}
	sizeMB := func(root, dir string) (int64, bool) {
		home, err := sys.OpenHome(root, -1, -1)
		if err != nil {
			return 0, false
		}
		defer func() { _ = home.Close() }()
		info, err := home.Stat(dir)
		if err != nil || !info.IsDir() {
			return 0, false
		}
		kib, _ := home.DiskUsage(dir)
		return kib / 1024, true
	}
	usedMB, ok := sizeMB(d.p.Home, box.AgentdStateFile(d.p, "trails"))
	if !ok {
		return
	}
	indexMB, _ := sizeMB(box.WebStateDir(d.p), box.WebStateDir(d.p))
	if limit, err := strconv.ParseInt(maxMB, 10, 64); err == nil && digitsOnly(maxMB) && limit > 0 && usedMB > limit {
		d.warn("trails", fmt.Sprintf("%d MB of trails exceeds limits.trail_max_mb (%s). The next daily prune shrinks them", usedMB, maxMB))
	} else {
		d.ok("trails", fmt.Sprintf("%d MB of trails (cap %s MB), index %d MB (derived, rebuildable)", usedMB, maxMB, indexMB))
	}
}

func (d *Doctor) checkAgentd() {
	if isRegular(d.s.FS, d.p.Paused) {
		d.ok("agentd", "on standby ("+d.p.Paused+"; the service stays up)")
		return
	}
	st := d.statusInfo()
	if !st.exists {
		d.warn("agentd", "no status yet at "+st.path)
		return
	}
	if st.problem != "" {
		d.warn("agentd", render.Line(st.problem)+". agentd and abox may differ in version. Run sudo abox upgrade")
		return
	}
	now := d.s.Now()
	doc := st.doc
	if doc == nil {
		doc = &box.StatusDoc{}
	}
	state, age := agentdBeat(doc, now.Unix())

	last := doc.LastOutcome
	if last == nil {
		last = &box.LastOutcome{}
	}
	switch {
	case state == "running":
		phases := make([]string, 0, len(doc.Runs))
		for _, run := range doc.Runs {
			phases = append(phases, or(run.Phase, state))
		}
		phase := strings.Join(phases, ", ")
		if phase == "" {
			phase = state
		}
		if age > 900 {
			d.fail("heartbeat", fmt.Sprintf("no heartbeat for %ds during %s. The daemon is not ticking. See sudo abox journal -n 50", age, phase))
		} else {
			d.ok("agentd", fmt.Sprintf("%s (heartbeat %ds ago)", phase, age))
			for _, run := range doc.Runs {
				name := ""
				if len(doc.Runs) > 1 {
					name = or(run.Thread, "?") + " "
				}
				d.checkProgress(run, name+or(run.Phase, state), or(run.Phase, state), now)
			}
		}
		// a run in flight keeps going while the repo host refuses its credential; its delivery waits
		if doc.Error != "" {
			d.fail(statusHost(doc), doc.Error)
		}
	case state == "error":
		d.agentdFailed(doc)
	case state == "idle" && last.Outcome == "blocked":
		d.warn("agentd", "last run blocked: "+or(last.Reason, "unknown"))
	case state == "idle":
		if age > 1800 {
			d.warn("agentd", fmt.Sprintf("no completed cycle for %ds. Check that abox-agentd.service is running", age))
		} else {
			d.ok("agentd", fmt.Sprintf("idle (last cycle %ds ago)", age))
		}
	case state == "paused":
		d.warn("agentd", "the status shows standby, but "+d.p.Paused+" is missing. The daemon takes new work at its next tick")
	default:
		d.ok("agentd", state)
	}

	if until := doc.RateLimitedUntil; until != "" {
		if t, ok := render.ParseTimestamp(until); ok && t.Unix() > now.Unix() {
			d.warn(statusHost(doc), "rate limited, so discovery backs off until "+until)
		}
	}
	d.checkSourceCredentials(doc)
}

func statusHost(doc *box.StatusDoc) string {
	if doc.RepoHost == nil {
		return "repo host"
	}
	return or(doc.RepoHost.Name, "repo host")
}

// checkSourceCredentials: an event source whose credential is refused pauses that source's work.
func (d *Doctor) checkSourceCredentials(doc *box.StatusDoc) {
	for _, name := range sortedKeys(doc.Sources) {
		if hint := doc.Sources[name].Error; hint != "" && hint != doc.Error {
			d.warn("agentd", "source "+name+": "+render.Line(hint))
		}
	}
}

func agentdBeat(doc *box.StatusDoc, now int64) (state string, age int64) {
	if doc == nil {
		doc = &box.StatusDoc{}
	}
	beat := or(doc.Heartbeat, doc.UpdatedAt)
	return or(doc.State, "unknown"), secondsSince(beat, time.Unix(now, 0))
}

// checkProgress: a turn with no agent activity (else output or cost) for limits.stall_min is stalled. Delivery is not judged.
func (d *Doctor) checkProgress(run box.RunStatus, label, phase string, now time.Time) {
	switch phase {
	case "triaging", "building", "correcting":
	default:
		return
	}
	stamp, what := run.LastActivityAt, "agent activity"
	if stamp == "" {
		stamp, what = run.LastProgressAt, "output or cost"
	}
	if stamp == "" {
		return
	}
	cfg := d.deployedConfig()
	window, stalled := cfg.Limits.StallWindowMin(), max(secondsSince(stamp, now), 0)
	switch {
	case window == 0:
		d.ok("progress", fmt.Sprintf("%s: last %s %d min ago (limits.stall_min is 0: no stalled-run check)", label, what, stalled/60))
	case float64(stalled) > window*60:
		d.fail("progress", fmt.Sprintf("%s: no %s for %d min (limits.stall_min %s). agentd interrupts a silent turn and nudges it once before it blocks the run; a long-running tool call may still be working. See sudo abox journal -n 50, or comment `%s stop` on the issue",
			label, what, stalled/60, strconv.FormatFloat(window, 'f', -1, 64), cfg.Mentions.Prefix()))
	default:
		d.ok("progress", fmt.Sprintf("%s: last %s %d min ago", label, what, stalled/60))
	}
}

// checkCapacity: a box that cannot be measured (a sandbox) has no capacity.json and says nothing.
func (d *Doctor) checkCapacity() {
	file := box.CapacityFile(d.p)
	machine, measureErr := d.ab.MeasureMachine()
	data, err := d.s.FS.ReadFileLimit(file, readLimit)
	if err != nil {
		if measureErr == nil {
			d.warn("capacity", file+" is missing, so agentd runs one job at a time. Run sudo abox config sync")
		}
		return
	}
	c, err := box.ReadCapacity(data)
	if err != nil {
		d.warn("capacity", err.Error()+", so agentd runs one job at a time. Run sudo abox config sync")
		return
	}
	healthy := true
	if measureErr == nil && !machine.SameHardware(c.Machine) {
		d.warn("capacity", fmt.Sprintf("%s describes other hardware (%d cores, %s) than the box has (%d cores, %s). Run sudo abox config sync",
			file, c.Machine.Cores, box.GiBText(c.Machine.MemTotalBytes), machine.Cores, box.GiBText(machine.MemTotalBytes)))
		healthy = false
	}
	if c.Override > 0 && 2*c.Override > 3*c.Computed {
		d.warn("capacity", fmt.Sprintf("limits.max_parallel_runs is %d, more than half over the %d the box carries (limited by %s), so runs may run short of %s",
			c.Override, c.Computed, c.LimitedBy, map[string]string{"cpu": "processor time", "ram": "memory", "disk": "disk"}[c.LimitedBy]))
		healthy = false
	}
	// the slots count runs, not builders: a run with a team runs up to max_builders_per_run
	if b := d.deployedConfig().Limits.BuildersPerRun(); b > 1 && c.Slots*b > c.Machine.Cores {
		d.warn("capacity", fmt.Sprintf("limits.max_builders_per_run is %d, so %d runs at once may run %d builders on %d cores and run short of processor time",
			b, c.Slots, c.Slots*b, c.Machine.Cores))
		healthy = false
	}
	if measureErr == nil {
		meminfo, _ := d.s.FS.ReadFileLimit(filepath.Join(d.p.Root, "/proc/meminfo"), readLimit)
		if avail, ok := box.ParseMemAvailable(string(meminfo)); ok && avail < box.RunMemGiB<<30 {
			d.warn("capacity", fmt.Sprintf("%s of memory available, less than one run needs (%d GiB), so a new run waits for more", box.GiBText(avail), box.RunMemGiB))
			healthy = false
		}
		if machine.DiskFreeBytes < box.RunDiskGiB<<30 {
			d.warn("capacity", fmt.Sprintf("%s free on the agents' disk, less than one run needs (%d GiB), so a new run waits for more", box.GiBText(machine.DiskFreeBytes), box.RunDiskGiB))
			healthy = false
		}
	}
	if healthy {
		runs := "runs"
		if c.Slots == 1 {
			runs = "run"
		}
		d.ok("capacity", fmt.Sprintf("%d %s at once %s", c.Slots, runs, strings.TrimPrefix(c.Summary(), fmt.Sprint(c.Slots)+" ")))
	}
}

// checkBudgets is informational: a budget never fails the doctor.
func (d *Doctor) checkBudgets() {
	st := d.statusInfo()
	spent := ""
	if st.exists && st.doc != nil {
		spent = st.doc.SpendToday(d.s.Now().UTC().Format("2006-01-02"))
	}
	if spent == "" {
		d.sessionSpendAlone()
	} else {
		limit := or(st.doc.BudgetDayUSD.String(), "0")
		s, l := number(spent), number(limit)
		// the limit is the runs' only: sessions are never capped
		sessions := " by runs, " + render.USD(d.sessionSpendToday()) + " by sessions"
		of := render.USDString(spent) + " of " + render.USDString(limit) + " spent today (UTC)" + sessions
		switch {
		case !(l > 0):
			d.ok("budget", render.USDString(spent)+" spent today (UTC)"+sessions+", with no daily limit")
		case s >= l:
			d.warn("budget", of+". The runs' daily limit is reached, so no new run starts until 00:00 UTC (limits.max_cost_per_day_usd)")
		case s >= 0.8*l:
			d.warn("budget", of+". The runs spent 80 % or more of their daily limit. At the limit, no new run starts until 00:00 UTC (limits.max_cost_per_day_usd)")
		default:
			d.ok("budget", of)
		}
	}
	if st.exists && st.doc != nil {
		for _, model := range st.doc.UnpricedModels {
			d.warn("unpriced model", "no price for "+model+": its cost shows as $0 and no cost limit applies to it. Set models.<id>.cost in the config")
		}
	}
}

type statusState struct {
	path   string
	exists bool
	// doc: agentd's document, nil when it could not be read; problem: why a JSON file is not that document.
	doc     *box.StatusDoc
	problem string
}

func (d *Doctor) statusInfo() statusState {
	if d.statusRead {
		return d.status
	}
	d.statusRead = true
	st := statusState{path: box.AgentdStateFile(d.p, "status.json")}
	data, state := d.readAccountFile(st.path)
	st.exists = state != fileStateMissing
	if state == fileStateOK {
		doc, err := box.ReadStatusDoc(data)
		if err != nil && json.Valid(data) {
			st.problem = err.Error()
		}
		st.doc = doc
	}
	d.status = st
	return st
}

func (d *Doctor) test() bool { return testhooks.Test(d.s.Getenv) }

func (d *Doctor) unitLines(path string) []string {
	data, err := d.s.FS.ReadFileLimit(path, readLimit)
	if err != nil {
		return nil
	}
	return textLines(data)
}

func secondsSince(ts string, now time.Time) int64 {
	t, ok := render.ParseTimestamp(ts)
	if !ok {
		return 0
	}
	return now.Unix() - t.Unix()
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func positiveInteger(s string) bool { return digitsOnly(s) && strings.Trim(s, "0") != "" }

func number(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}
