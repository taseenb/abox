package diag

import (
	"bytes"
	"cmp"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

func (d *Doctor) checkPlatform() {
	osRelease := sys.OSReleasePath(d.s.Getenv)
	id, version := sys.Distro(d.s.FS, osRelease)
	switch {
	case sys.DistroSupported(id, version):
		d.ok("distribution", id+" "+version)
	case id == "unknown" || version == "unknown":
		d.warn("distribution", "cannot read "+osRelease)
	default:
		d.warn("distribution", id+" "+version+" is outside the supported set (Ubuntu 24.04/26.04, Debian 12/13)")
	}
	machine := d.uname()
	if sys.ArchSupported(machine) {
		d.ok("architecture", machine)
	} else {
		d.fail("architecture", machine+" is not supported (x86_64 or aarch64)")
	}
}

func (d *Doctor) checkInstance() {
	m := d.manifestInfo()
	if !m.exists {
		if d.phase2() {
			d.warn("instance manifest", "no "+d.p.Instance+" although abox's units are installed")
		} else {
			d.fail("instance manifest", "missing "+d.p.Instance)
		}
		return
	}
	if m.valid {
		d.ok("instance manifest", cmp.Or(m.in.InstallID, "?"))
		return
	}
	if m.err != nil {
		d.fail("instance manifest", d.p.Instance+" is not valid "+box.InstanceSchema+": "+m.err.Error())
		return
	}
	d.fail("instance manifest", d.p.Instance+" is not valid "+box.InstanceSchema)
}

// checkInstanceDrift: with --fix a missing object only warns: the installer restores it, not the doctor.
func (d *Doctor) checkInstanceDrift() {
	m := d.manifestInfo()
	if !m.exists || !m.read {
		return
	}
	var recorded []string
	for _, p := range m.in.Paths {
		recorded = append(recorded, p.Path)
	}
	for _, f := range m.in.Files {
		recorded = append(recorded, f.Path)
	}
	var missing []string
	for _, path := range recorded {
		if path == "" {
			continue
		}
		if _, err := d.s.FS.Lstat(path); err != nil {
			missing = append(missing, path)
		}
	}
	for _, name := range m.in.Units {
		if name == "" {
			continue
		}
		path := filepath.Join(d.p.Systemd, name)
		if !isRegular(d.s.FS, path) {
			missing = append(missing, path)
		}
	}
	if len(missing) == 0 {
		d.ok("manifest drift", "every recorded object exists")
	} else if d.opt.Fix {
		d.warn("manifest drift", fmt.Sprintf("%d missing object(s). Run the installer again to restore them", len(missing)))
	} else {
		d.fail("manifest drift", "missing: "+strings.Join(missing, " "))
	}
}

func (d *Doctor) checkAccount() {
	m := d.manifestInfo()
	if !m.exists {
		return
	}
	user := m.in.Account.Name
	if user == "" {
		d.fail("service account", "instance manifest has no account")
		return
	}
	entry, exists := sys.LookupPasswd(d.ctx, d.s.Runner, user)
	if !exists {
		d.fail("service account", user+" is recorded but does not exist")
		return
	}
	if !strings.Contains(entry.GECOS, d.p.Marker) {
		d.fail("service account", user+" exists without the "+d.p.Marker+" marker")
		return
	}
	if !d.accountVerify(user, entry) {
		d.fail("service account", user+" marker is present but home/mode/shell/groups drift")
		return
	}
	d.ok("service account", user+" (marker, nologin, no supplementary groups)")
}

func (d *Doctor) accountVerify(user string, entry sys.PasswdEntry) bool {
	return d.verifyAccountAt(user, d.p.Home, entry)
}

func (d *Doctor) verifyAccountAt(user, home string, entry sys.PasswdEntry) bool {
	return d.accountDrift(user, home, entry) == ""
}

// checkAgentsAccount: no ACL may sit on either home or the service account's state (an agent could set one).
func (d *Doctor) checkAgentsAccount() {
	m := d.manifestInfo()
	if !m.exists || !m.valid {
		return
	}
	acct := m.in.AgentAccount
	if acct.Name == "" {
		d.fail("agents account", "the instance manifest has no agents' account. Run the installer again with sudo abox upgrade")
		return
	}
	entry, exists := sys.LookupPasswd(d.ctx, d.s.Runner, acct.Name)
	if !exists {
		d.fail("agents account", acct.Name+" is recorded but does not exist")
		return
	}
	if !strings.Contains(entry.GECOS, box.AgentMarker) {
		d.fail("agents account", acct.Name+" exists without the "+box.AgentMarker+" marker")
		return
	}
	home := acct.Home
	if home == "" {
		home = entry.Home
	}
	// the docker group is root on the box; the agents' containers are rootless
	if !d.test() {
		if groups, _ := sys.SupplementaryGroups(d.ctx, d.s.Runner, acct.Name); slices.Contains(groups, "docker") {
			d.fail("agents account", acct.Name+" is in the docker group, which is root on this box through the root engine's socket. Run sudo gpasswd -d "+
				acct.Name+" docker to remove it")
			return
		}
	}
	if acct.Name == d.p.User || home == d.p.Home || !d.verifyAccountAt(acct.Name, home, entry) {
		d.fail("agents account", acct.Name+" marker is present but home/mode/shell/groups drift")
		return
	}
	agents := box.AgentAccount{User: acct.Name, Group: acct.Group, UID: strconv.FormatUint(uint64(acct.UID), 10), Home: home}
	if agents.Group == "" {
		agents.Group = acct.Name
	}
	for _, row := range box.AgentManifestRows(agents, d.phase2()) {
		if problem := d.rowDrift(row); problem != "" {
			d.fail("agents account", problem)
			return
		}
	}
	if !d.test() {
		for _, path := range []string{d.p.Home, box.AgentdStateDir(d.p), box.ReposDir(d.p), home} {
			if sys.HasACL(path) {
				d.fail("agents account", path+" has an ACL, which an agent could have set. Run sudo setfacl -R -b "+path+" to remove it")
				return
			}
		}
	}
	d.ok("agents account", acct.Name+" (marker, nologin, no supplementary groups, its own home)")
}

// checkWebAccount: its unit gives the account the service account's group; no other supplementary group is allowed.
func (d *Doctor) checkWebAccount() {
	m := d.manifestInfo()
	if !m.exists || !m.valid {
		return
	}
	const upgrade = ". Run the installer again with sudo abox upgrade"
	name := m.in.WebAccount.Name
	if name == "" {
		d.fail("web account", "the instance manifest has no web account"+upgrade)
		return
	}
	entry, exists := sys.LookupPasswd(d.ctx, d.s.Runner, name)
	if !exists {
		d.fail("web account", name+" is recorded but does not exist"+upgrade)
		return
	}
	if !strings.Contains(entry.GECOS, box.WebMarker) {
		d.fail("web account", name+" exists without the "+box.WebMarker+" marker")
		return
	}
	for _, other := range []string{m.in.Account.Name, m.in.AgentAccount.Name} {
		if o, ok := sys.LookupPasswd(d.ctx, d.s.Runner, other); ok && other != "" && (o.UID == entry.UID || o.GID == entry.GID) {
			d.fail("web account", name+" shares a uid or a group with "+other+upgrade)
			return
		}
	}
	if !d.test() {
		if entry.Shell != "/usr/sbin/nologin" {
			d.fail("web account", name+" has the login shell "+entry.Shell+upgrade)
			return
		}
		groups, _ := sys.SupplementaryGroups(d.ctx, d.s.Runner, name)
		for _, group := range groups {
			if group != "" && group != name {
				d.fail("web account", name+" is in the group "+group+", but only the web unit may give it the service account's group. Run sudo gpasswd -d "+name+" "+group+" to remove it")
				return
			}
		}
	}
	if file := d.webUnreadable(); file != "" {
		d.fail("web account", file+" is not readable by "+name+", because its group cannot read it. Run sudo abox doctor --fix to repair it")
		return
	}
	if reads, err := d.quietBox().WebOverReads(); err == nil && len(reads.Paths) > 0 {
		d.warn("web account", overReads(name, d.p.Home, reads))
		return
	} else if err == nil && reads.Cut {
		d.warn("web account", fmt.Sprintf("the walk of %s stopped at %d entries. What lies past them was not checked for what %s can read", d.p.Home, apply.WebWalkLimit, name))
		return
	}
	d.ok("web account", name+" (marker, nologin, its own uid and group, no supplementary groups)")
}

func overReads(name, home string, reads apply.WebReads) string {
	n := len(reads.Paths)
	count := strconv.Itoa(n) + " path"
	if n > 1 {
		count += "s"
	}
	if reads.Cut {
		count = "at least " + count + " (the walk stops there: each sudo abox doctor --fix goes on where the last stopped)"
	}
	first := reads.Paths[:min(n, 5)]
	list := strings.Join(first, ", ")
	if n > len(first) {
		list += fmt.Sprintf(", and %d more", n-len(first))
	}
	return fmt.Sprintf("%s can read %s of %s that agentd does not share (%s). Run sudo abox doctor --fix to remove their group and other access. Nothing is deleted",
		name, count, home, list)
}

func (d *Doctor) webUnreadable() string {
	state := box.WebReadDirs(d.p)[0]
	files := []string{filepath.Join(state, "status.json"), filepath.Join(state, "runs.jsonl")}
	trails := filepath.Join(state, "trails")
	if entries, err := d.s.FS.ReadDir(trails); err == nil {
		for _, e := range entries {
			if e.Type().IsRegular() && box.WebTrailFile(e.Name()) {
				files = append(files, filepath.Join(trails, e.Name()))
			}
		}
	}
	for _, file := range files {
		if info, err := d.s.FS.Lstat(file); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o040 == 0 {
			return file
		}
	}
	return ""
}

func (d *Doctor) rowDrift(row box.ManifestRow) string {
	info, err := d.s.FS.Lstat(row.Path)
	if err != nil || !info.IsDir() {
		return row.Path + " is missing"
	}
	if !d.test() {
		uid, gid, ok := sys.FileOwner(info)
		owner, ownerOK := sys.UserName(d.ctx, d.s.Runner, strconv.Itoa(uid))
		group, groupOK := sys.GroupName(d.ctx, d.s.Runner, strconv.Itoa(gid))
		if !ok || !ownerOK || !groupOK || owner != row.Owner || group != row.Group {
			return fmt.Sprintf("%s owner %s:%s, expected %s:%s", row.Path, owner, group, row.Owner, row.Group)
		}
	}
	if mode := unixMode(info.Mode()); mode != uint32(row.Mode) {
		return fmt.Sprintf("%s mode %o, expected %04o", row.Path, mode, row.Mode)
	}
	return ""
}

func (d *Doctor) checkManifest() {
	phase2 := d.phase2()
	drift := d.manifestDrift(phase2)
	if len(drift) == 0 {
		d.ok("manifest", "ownership and modes match")
		return
	}
	if d.opt.Fix {
		// a second look: a row root cannot converge (a link) must not pass --fix
		_ = d.quietBox().ManifestApply(phase2, d.logGroup(), nil)
		if drift = d.manifestDrift(phase2); len(drift) == 0 {
			d.ok("manifest", "drift repaired")
			return
		}
		d.fail("manifest", "drift remains after the repair")
	} else {
		d.fail("manifest", "drift detected. Run sudo abox doctor --fix")
	}
	for _, line := range drift {
		d.note("    " + line + "\n")
	}
}

func (d *Doctor) manifestDrift(phase2 bool) []string {
	var drift []string
	for _, row := range box.OwnedRows(d.p, phase2, d.logGroup()) {
		if info, err := d.s.FS.Stat(row.Path); err != nil || !info.IsDir() {
			drift = append(drift, "  [fail] "+row.Path+" is missing")
			continue
		}
		// Lstat, not Stat: a row that is a link is drift; nothing is read through it
		info, err := d.s.FS.Lstat(row.Path)
		if err != nil {
			if !testhooks.Test(d.s.Getenv) {
				drift = append(drift, fmt.Sprintf("  [fail] %s owner ?:?, expected %s:%s", row.Path, row.Owner, row.Group))
			}
			drift = append(drift, fmt.Sprintf("  [fail] %s mode ?, expected %04o", row.Path, row.Mode))
			continue
		}
		// the test sandbox cannot own files as root
		if !testhooks.Test(d.s.Getenv) {
			uid, gid, ok := sys.FileOwner(info)
			owner, ownerOK := sys.UserName(d.ctx, d.s.Runner, strconv.Itoa(uid))
			group, groupOK := sys.GroupName(d.ctx, d.s.Runner, strconv.Itoa(gid))
			if !ok || !ownerOK || !groupOK || owner != row.Owner || group != row.Group {
				if !ok || !ownerOK {
					owner = "UNKNOWN"
				}
				if !ok || !groupOK {
					group = "UNKNOWN"
				}
				drift = append(drift, fmt.Sprintf("  [fail] %s owner %s:%s, expected %s:%s", row.Path, owner, group, row.Owner, row.Group))
			}
		}
		if mode := unixMode(info.Mode()); mode != uint32(row.Mode) {
			shown := fmt.Sprintf("%o", mode)
			if shown == "0" {
				shown = ""
			}
			drift = append(drift, fmt.Sprintf("  [fail] %s mode %s, expected %04o", row.Path, shown, row.Mode))
		}
	}
	return append(drift, d.reservedHomeDrift()...)
}

// reservedHomeDrift: each existing reserved_home folder of the harness is the agents' own, not a link. A missing one is
// the harness's to make; --fix does not repair these.
func (d *Doctor) reservedHomeDrift() []string {
	h := apply.ActiveHarnessManifest(d.s.FS, d.p).HarnessProfile()
	if h == nil {
		return nil
	}
	a := d.ab.Agents()
	var drift []string
	for _, rh := range h.ReservedHome {
		rel, ok := strings.CutPrefix(rh, "~/")
		if !ok || a.Home == "" {
			continue
		}
		path := filepath.Join(a.Home, filepath.FromSlash(rel))
		info, err := d.s.FS.Lstat(path)
		switch {
		case err != nil:
		case info.Mode()&fs.ModeSymlink != 0:
			drift = append(drift, "  [fail] "+path+" is a link (the harness's reserved home is the agents' own folder)")
		case !testhooks.Test(d.s.Getenv):
			if uid, _, ok := sys.FileOwner(info); !ok || strconv.Itoa(uid) != a.UID {
				drift = append(drift, fmt.Sprintf("  [fail] %s owner uid %d, expected %s (the agents')", path, uid, a.User))
			}
		}
	}
	return drift
}

func (d *Doctor) checkTree() {
	var missing []string
	for _, path := range []string{
		filepath.Join(d.p.Bin, "abox"),
	} {
		if !isRegular(d.s.FS, path) {
			missing = append(missing, path)
		}
	}
	if len(missing) == 0 {
		d.ok("tool tree", d.p.Tree)
	} else {
		d.fail("tool tree", "missing: "+strings.Join(missing, " "))
	}
	d.checkBinary()

	link := filepath.Join(d.p.LocalBin, "abox")
	if info, err := d.s.FS.Lstat(link); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		target, _ := d.s.FS.Readlink(link)
		if target == filepath.Join(d.p.Bin, "abox") {
			d.ok("cli", link)
		} else {
			d.fail("cli", link+" points at "+target)
		}
	} else {
		d.warn("cli", link+" is not a symlink")
	}
}

func (d *Doctor) checkBinary() {
	bin := filepath.Join(d.p.Bin, "abox")
	want := ""
	if data, err := d.s.FS.ReadFileLimit(filepath.Join(d.p.Tree, "VERSION"), 1<<20); err == nil {
		want = strings.Join(strings.Fields(string(data)), "")
	}
	if !sys.Executable(bin) {
		d.fail("abox binary", bin+" is missing or not executable. Reinstall this release")
		return
	}
	says := d.runFirstLine(bin, "version")
	if want != "" && says == "abox "+want {
		d.ok("abox binary", says)
		return
	}
	shown := says
	if shown == "" {
		shown = "nothing"
	}
	if want == "" {
		want = "?"
	}
	d.fail("abox binary", fmt.Sprintf("%s reports '%s', but the release tree is abox %s. Reinstall this release", bin, shown, want))
}

func (d *Doctor) checkConfig() {
	source := ""
	if d.opt.AdminUser != "" && d.opt.AdminHome != "" {
		source = box.AdminConfigPath(d.opt.AdminHome)
	}
	if source != "" {
		if isRegular(d.s.FS, source) {
			d.configLine("admin config", source)
		} else {
			d.warn("admin config", "missing "+source)
		}
	}
	if !isRegular(d.s.FS, d.p.ConfigDeployed) {
		d.fail("deployed config", "missing "+d.p.ConfigDeployed)
		return
	}
	d.configLine("deployed config", d.p.ConfigDeployed)
	if source != "" && isRegular(d.s.FS, source) {
		a, errA := d.s.FS.ReadFileLimit(source, readLimit)
		b, errB := d.s.FS.ReadFileLimit(d.p.ConfigDeployed, readLimit)
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			d.warn("config drift", "the admin source differs from the deployed configuration. Run sudo abox config sync")
		}
	}
}

// configLine warns when the only problem is an outside extension the catalog leaves out (one cause, one failure).
func (d *Doctor) configLine(name, file string) {
	switch _, problems, leftOut := apply.CheckConfigFileLeftOut(d.s.FS, file, d.p.Tree, d.p); {
	case problems == nil:
		d.ok(name, file)
	case leftOut != nil:
		word := "outside extension " + leftOut[0]
		if len(leftOut) > 1 {
			word = "outside extensions " + strings.Join(leftOut, ", ")
		}
		d.warn(name, fmt.Sprintf("%s names %s, which the catalog leaves out. See its own line", file, word))
	default:
		d.fail(name, box.ConfigFault(file, problems))
	}
}

// telemetryEnv: what every abox unit sets so that no tool it runs reports usage or errors.
var telemetryEnv = []string{"DO_NOT_TRACK=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "OTEL_SDK_DISABLED=true"}

// checkTelemetry: the core's units and the harness's set telemetryEnv; the harness's also its manifest's settings.
func (d *Doctor) checkTelemetry() {
	var problems []string
	harness, others, settings := d.harnessUnit(), d.otherHarnessUnits(), ""
	for _, unit := range slices.Concat([]string{"abox-agentd.service", harness}, others, []string{"abox-web.service"}) {
		if unit == "" {
			continue
		}
		path := filepath.Join(d.p.Systemd, unit)
		if !isRegular(d.s.FS, path) {
			continue
		}
		data, _ := d.s.FS.ReadFileLimit(path, readLimit)
		lines := unquotedEnv(textLines(data)) // the harness's unit is rendered from its manifest: quoted words
		want := telemetryEnv
		if unit == harness || slices.Contains(others, unit) {
			want = append(slices.Clone(want), d.harnessSettingsOf(unit)...)
			settings = settingsSaid(settings, unit)
		}
		for _, expected := range want {
			if !hasLine(lines, "Environment="+expected) {
				problems = append(problems, unit+" lacks "+expected)
			}
		}
	}
	if settings != "" {
		problems = append(problems, d.harnessConfigMissing(harness)...)
	}
	if len(problems) == 0 {
		d.ok("telemetry", "telemetry is disabled"+settings)
	} else {
		d.fail("telemetry", strings.Join(problems, "; "))
	}
}

// harnessConfigMissing: the harness's missing deployed config files: their settings would go unchecked, so the row fails.
func (d *Doctor) harnessConfigMissing(unit string) []string {
	m := apply.ActiveHarnessManifest(d.s.FS, d.p)
	h := m.HarnessProfile()
	if h == nil || h.Admin == nil {
		return nil
	}
	var out []string
	for _, kind := range slices.Sorted(maps.Keys(h.Admin.Kinds)) {
		if f := h.Admin.File(kind); f != "" {
			if path := filepath.Join(apply.HarnessConfigDir(d.p, m.ID), f); !isRegular(d.s.FS, path) {
				out = append(out, unit+"'s config "+path+" is missing, so its settings are not checked. Run sudo abox config sync")
			}
		}
	}
	return out
}

func textLines(data []byte) []string {
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func hasLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

func (d *Doctor) checkCredentials() {
	d.checkRepoHost()
	d.checkProviderCredentials()
	// the harness server's password is its manifest's (a harness that serves no port has none)
	switch pw := apply.HarnessPassword(d.s.FS, d.p); {
	case pw == "":
	case d.ab.Store.Has(pw):
		d.ok("server credential", pw+" sealed")
	default:
		d.fail("server credential", pw+" is not sealed. Run the installer again. It generates the credential and never asks for it")
	}
	if m := d.manifestInfo(); m.exists {
		key := ""
		if m.in.Secrets.Key != nil {
			key = *m.in.Secrets.Key
		}
		switch {
		case strings.Contains(key, "host"):
			// systemd-creds warns of unencrypted media at every seal; said once here
			d.ok("credential sealing", "key mode "+key+". The key is the file /var/lib/systemd/credential.secret, so the credentials are as safe as that disk")
		case key != "":
			d.ok("credential sealing", "key mode "+key)
		default:
			d.warn("credential sealing", "the key mode is not recorded. Seal a credential again with sudo abox auth set, or reinstall")
		}
	}
}

func (d *Doctor) checkProviderCredentials() {
	cfg := d.providerConfig()
	keys := d.ab.Keys()
	uses := d.ab.InstalledModels(cfg, d.cat)
	found, said := false, []string{}
	for _, id := range apply.ModelProviders(cfg, uses) {
		if id == "" {
			continue
		}
		found, said = true, append(said, id)
		d.providerRow(cfg, keys, id, uses)
	}
	// with no harness there is no place for a model: the harness row says what to add first
	if !found && cfg.Harness != "" {
		restore := d.aboutHarness(cfg.Harness) // the default's model
		d.warn("model", "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>")
		restore()
	}
	d.checkExtensionModels(uses)
	d.checkModelPrices(cfg, d.cat, "")
	d.checkRoleModels(cfg, d.cat, d.harnessLabel(), "")
	d.checkOtherHarnessModels(cfg, keys, said)
}

// providerRow: provider id's row: its key sealed, the harness's own sign-in, or no key.
func (d *Doctor) providerRow(cfg *box.Config, keys box.Keys, id string, uses []apply.ModelUse) {
	switch {
	case !box.ValidProviderID(id):
		d.fail("provider "+id, "not a valid provider id (lower-case letters, digits, '.' and '-')")
	case keys.HasKey(id):
		d.ok("provider "+id, "key sealed ("+keys.CredName(id)+")")
	case cfg.SignIn(id) && len(apply.ModelUsers(uses, id)) == 0:
		login := ". Run sudo abox harness login " + cfg.Harness
		switch s := signinOf(func() string { return d.ab.Agents().Home }, d.root, apply.HarnessManifest(d.s.FS, d.p, cfg.Harness), d.now()); {
		case s != nil && s.State == "ended":
			d.warn("provider "+id, "no key, and the harness's sign-in ended on "+signinDate(s.EndsAt)+login)
		case s != nil && s.State == "none":
			d.warn("provider "+id, "no key, and the harness is not signed in"+login)
		default:
			d.ok("provider "+id, "no key. The harness's runs use its own sign-in. Run sudo abox "+box.SigninStatusVerb(cfg.Harness)+" to see it")
		}
	default:
		d.warn("provider "+id, "no key sealed. Run sudo abox provider login "+id)
	}
}

// checkExtensionModels: an extension's model that no longer resolves or has no key; its update is refused until it can.
func (d *Doctor) checkExtensionModels(uses []apply.ModelUse) {
	for _, u := range uses {
		name := "extension " + u.ID
		switch c := u.Choice; {
		case !c.OK:
			d.warn(name, fmt.Sprintf("%s's model %s no longer resolves, so its units keep the one they had and an update is refused: %s",
				u.Name, u.Model, c.Reason))
		case !d.ab.Store.Has(u.Credential):
			d.warn(name, fmt.Sprintf("%s runs on %s (%s) but provider %s has no key, so its units keep the model they had and an update is "+
				"refused. Run sudo abox provider login %s, or set %s to give %s another model", u.Name, c.Ref, c.Source, c.Provider,
				c.Provider, u.Option, u.Name))
		}
	}
}

// checkModelPrices: a model without a price counts as $0 and no cost limit stops it. prefix: the row names' ("" the
// default harness's, "ID " another's).
func (d *Doctor) checkModelPrices(cfg *box.Config, cat box.Catalog, prefix string) {
	var refs []string
	for _, m := range cfg.ModelsConfigured() {
		refs = append(refs, m.Ref)
	}
	for _, ref := range uniqueRefs(refs) {
		info := box.LookupModel(cfg, cat, ref)
		if info.Found != nil && *info.Found && !info.Priced {
			d.warn(prefix+"model price", "no price for "+ref+": its cost shows as $0 and no cost limit applies to it. Set providers.<id>.models.<m>.cost to give it one")
		}
	}
}

type fileState = apply.AccountFileState

const (
	fileStateMissing = apply.AccountFileMissing
	fileStateOK      = apply.AccountFileOK
)

func (d *Doctor) readAccountFile(path string) ([]byte, fileState) {
	return apply.ReadAccountFile(d.s.FS, d.p.Home, path)
}

func (d *Doctor) checkHostPolicy() {
	switch status, detail := apply.CodeHostLoginPolicy(d.s.FS, d.p, d.ab.Agents()); status {
	case "ok":
		d.ok("code-host login", detail)
	case "warn":
		d.warn("code-host login", detail)
	default:
		d.fail("code-host login", detail)
	}
}

// checkAdminTree: the deployed admin tree, checked as the render does (a copy with problems refuses the next apply).
func (d *Doctor) checkAdminTree() {
	dir := d.ab.AdminDeployed()
	if dir == "" {
		return
	}
	if _, err := d.s.FS.Lstat(dir); err != nil {
		return
	}
	set, problems, err := d.ab.ReadAdmin(dir)
	if err != nil {
		d.warn("admin files", err.Error())
		return
	}
	if problems == nil {
		problems = d.ab.CheckAdmin(d.p.ConfigDeployed, set)
	}
	if problems != nil {
		d.warn("admin files", fmt.Sprintf("%s has problems, so the harness's configuration does not render. The first one is: %s. Fix it, then run sudo abox config sync", dir, problems[0]))
		return
	}
	n := len(set.Files())
	word := "files"
	if n == 1 {
		word = "file"
	}
	d.ok("admin files", fmt.Sprintf("%d %s in %s", n, word, dir))
}

func (d *Doctor) checkRepos() {
	st := d.deployedInfo()
	if !st.exists {
		return
	}
	// an invalid deployed config reads as "no repositories"
	repos := d.deployedConfig().Repos
	if len(repos) == 0 {
		d.ok("repositories", "none are configured, so the daemon stays paused")
		return
	}
	for _, repo := range repos {
		slug := repo.Slug
		if !repo.Enabled() || slug == "" {
			continue
		}
		// agentd's own bare repository; the agents' working tree is made by the next run
		if info, err := d.s.FS.Stat(filepath.Join(box.RepoOf(d.p, slug), "HEAD")); err == nil && info.Mode().IsRegular() {
			d.ok("repo "+slug, "cloned")
		} else {
			// agentd clones it at its first run
			d.ok("repo "+slug, "cloned at its first run")
		}
	}
	for _, repo := range repos {
		slug := repo.Slug
		if !repo.Enabled() || slug == "" {
			continue
		}
		tests := len(repo.Test)
		if tests == 0 {
			d.warn("tests "+slug, "no test command is configured, so every PR shows \"No tests configured\" and nothing gates the change. Set repos[].test in the config")
		} else {
			plural := ""
			if tests != 1 {
				plural = "s"
			}
			d.ok("tests "+slug, fmt.Sprintf("%d test command%s", tests, plural))
		}
	}
}
