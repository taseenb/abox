package life

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
)

type UninstallOptions struct {
	DryRun, Yes                                 bool
	PurgeData, PurgeLogs, PurgeConfig           bool
	PurgePackages, KeepAccount, KeepCredentials bool
	KeepWorkspace                               string
}

type Uninstall struct {
	Ctx  context.Context
	S    sys.Session
	P    box.Paths
	Box  *apply.Box
	Acct *Account
	Test bool
	Opt  UninstallOptions
	// Progress shows each phase as one line (the command's steps); nil: each phase's line is written to the output.
	Progress StepProgress
	// Ask is the one question, after the plan, on a terminal (nil: none, --yes skips it); its yes stands for --yes.
	Ask func() (bool, error)

	manifest               box.Instance
	adminHome              string
	retained, left         []string // left: what the plan keeps and no purge removes
	recordsAccount         bool
	agents                 *AgentsAccount
	agentsName, agentsHome string
	dev                    *DevAccount
	devName, devHome       string
	web                    *WebAccount
	webName                string
	wsHome, wsUser         string
	recorded               []string // every path the manifest records, which the last step verifies are gone
	extGone                map[string]bool
	extData                []string
	keptCreds              map[string]string
	AptBusy                func() (sys.AptHolder, bool)
	Sleep                  func(time.Duration)
}

func (u *Uninstall) Run() error {
	info, statErr := u.S.FS.Stat(u.P.Instance)
	exists := statErr == nil && info.Mode().IsRegular()
	if !exists {
		fmt.Fprintf(u.shown(), "abox is not installed here (%s is missing). Nothing to remove.\n", u.P.Instance)
		return nil
	}
	in, err := u.readManifest()
	if err != nil {
		return err
	}
	u.manifest = *in
	u.Acct.P = u.P

	u.adminHome = cmp.Or(in.Admin.Home, u.S.Getenv("ABOX_ADMIN_HOME"))
	u.recorded = nil
	for _, it := range in.Paths {
		u.recorded = append(u.recorded, it.Path)
	}
	for _, it := range in.Files {
		u.recorded = append(u.recorded, it.Path)
	}
	for _, name := range in.Units {
		if name != "" {
			u.recorded = append(u.recorded, u.P.Systemd+"/"+name)
		}
	}
	if account := in.Account; account.Name != "" {
		u.recordsAccount = true
		u.P.User = account.Name
		u.P.Home = cmp.Or(account.Home, u.P.Home)
		u.P.Group = cmp.Or(account.Group, u.P.Group)
		u.Acct.P = u.P
	}
	u.agents = NewAgentsAccount(u.Acct)
	u.agentsName = u.agents.recordedAgents()
	u.dev = NewDevAccount(u.Acct)
	u.devName, u.devHome = u.dev.recordedDev(), in.DevAccount.Home
	u.web = NewWebAccount(u.Acct)
	u.webName = u.web.recordedWeb()
	u.agentsHome = in.AgentAccount.Home
	u.wsHome, u.wsUser = u.P.Home, u.P.User
	if u.agentsName != "" && u.agentsHome != "" {
		u.wsHome, u.wsUser = u.agentsHome, u.agentsName
	}

	u.plan()
	if !u.Opt.DryRun {
		if err := u.confirm(); err != nil {
			return err
		}
		// the apply lock to the end: nothing applies to a box being taken away
		lock, err := sys.AcquireApplyLock(u.Ctx, u.P.Etc, u.S.Getenv, engine.ApplyLockWait)
		if err != nil {
			return err
		}
		defer lock.Release()
	}
	ids := u.installedIDs()
	accounts := ""
	if !u.Opt.KeepAccount && (u.recordsAccount || u.agentsName != "" || u.devName != "" || u.webName != "") {
		accounts = "Removed the accounts"
	}
	packages := ""
	if u.Opt.PurgePackages {
		packages = "Removed the packages abox installed"
	}
	res := Steps{Out: u.out(), Now: u.S.Now}.Run([]Step{
		{Do: u.phase("Copying the workspace", u.copiedWorkspace, u.workspace)},
		{Do: u.phase("Removing the extensions", u.removedExtensions(ids), u.extensions)},
		{Do: u.phase("Removing the units and credentials", say("Removed abox's units and credentials"), func() error {
			if err := u.devRuntime(); err != nil {
				return err
			}
			if err := u.units(); err != nil {
				return err
			}
			return u.credentials()
		})},
		{Do: u.phase("Removing the files", say("Removed the tool tree and abox's files"), func() error {
			for _, do := range []func() error{u.files, u.directories, u.backups} {
				if err := do(); err != nil {
					return err
				}
			}
			return nil
		})},
		{Do: u.phase("Removing the accounts", say(accounts), u.accounts)},
		{Do: u.phase("Recording what is kept", say(""), u.record)},
		{Do: u.phase("Removing the packages", say(packages), u.hostPackages)},
		{Do: u.verify},
	})
	if res.Err != nil {
		return res.Err
	}
	if u.Opt.DryRun {
		fmt.Fprintln(u.shown(), "Dry run: nothing was changed. Add -v to list each removal.")
		return nil
	}
	u.summary()
	return nil
}

// 1. workspace: the clones and the person's work folders, said in the plan, copied with --keep-workspace (confirm
// refused them without it or --yes)
func (u *Uninstall) workspace() error {
	if u.Opt.KeepAccount || u.Opt.KeepWorkspace == "" {
		return nil
	}
	if len(u.workspaceEntries()) > 0 {
		if err := u.copyWorkspace(u.Opt.KeepWorkspace); err != nil {
			return err
		}
	}
	return u.copyPersonWork(u.Opt.KeepWorkspace)
}

// copiedWorkspace: the workspace phase's line, none when nothing was copied.
func (u *Uninstall) copiedWorkspace() string {
	if u.Opt.KeepAccount || u.Opt.KeepWorkspace == "" || !u.exists(u.Opt.KeepWorkspace) {
		return ""
	}
	return u.copiedLine(u.Opt.KeepWorkspace)
}

// 2. units
func (u *Uninstall) units() error {
	drop := func(name string) error {
		if !u.would("systemctl", "disable", "--now", name) {
			sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "disable", "--now", name)
		}
		return u.remove(u.P.Systemd + "/" + name)
	}
	for _, name := range u.manifest.Units {
		if name == "" || name == box.FirewallUnit {
			continue
		}
		if err := drop(name); err != nil {
			return err
		}
	}
	// the firewall goes last, once nothing of the agents runs
	if slices.Contains(u.manifest.Units, box.FirewallUnit) {
		if u.agentsName != "" && u.agents.exists(u.agentsName) {
			manager := "user@" + u.agents.accounts().UID(u.Ctx, u.agentsName) + ".service"
			if !u.would("systemctl", "stop", manager) {
				sys.SystemctlWarn(u.Ctx, u.S.Runner, u.warn, "stop", manager)
			}
		}
		if err := drop(box.FirewallUnit); err != nil {
			return err
		}
	}
	if !u.would("systemctl", "reset-failed", "abox-*") {
		_ = sys.Systemctl(u.Ctx, u.S.Runner, "reset-failed", "abox-*") // nothing failed, or nothing to reset: no matter
	}
	return nil
}

// 3. sealed credentials with provenance=created
func (u *Uninstall) credentials() error {
	for _, it := range u.manifest.Secrets.Items {
		name, file, prov := it.Name, it.File, it.Provenance
		if name == "" {
			continue
		}
		switch {
		case u.Opt.KeepCredentials:
			u.info("kept credential %s (--keep-credentials)", name)
		case prov != "created":
			u.info("kept shared/adopted credential %s (provenance %s)", name, prov)
		case u.keptCreds[name] != "":
			u.info("kept %s because extension %s's data are kept", name, u.keptCreds[name])
		default:
			if err := u.remove(file); err != nil {
				return err
			}
		}
	}
	return nil
}

// 4. recorded files and links (not the manifest itself)
func (u *Uninstall) files() error {
	for _, it := range u.manifest.Files {
		path, kind := it.Path, it.Kind
		if path == "" || path == u.P.Instance {
			continue
		}
		if kind == "file" && strings.HasPrefix(path, u.adminHome+"/.abox/") && !u.Opt.PurgeConfig {
			u.info("kept admin file %s (use --purge-config to remove)", path)
			continue
		}
		if err := u.remove(path); err != nil {
			return err
		}
		// the agents' user manager's drop-in: its folder too, once nothing else is in it
		if apply.IsUserWallDropIn(u.P, path) && !u.Opt.DryRun {
			_ = u.S.FS.Remove(filepath.Dir(path))
		}
	}
	return nil
}

// 5. recorded directories, deepest first, then the web UI's state, probes' records and catalogs
func (u *Uninstall) directories() error {
	var dirs []string
	for _, it := range u.manifest.Paths {
		dirs = append(dirs, it.Path)
	}
	sort.SliceStable(dirs, func(i, j int) bool { // longer first, then reversed bytes
		if len(dirs[i]) != len(dirs[j]) {
			return len(dirs[i]) > len(dirs[j])
		}
		return dirs[i] > dirs[j]
	})
	for _, path := range dirs {
		if path == "" {
			continue
		}
		switch path {
		case u.P.Home, u.devHome, u.agentsHome:
			if u.Opt.KeepAccount {
				u.info("kept account home %s (--keep-account)", path)
			} else if !u.accountStays(path) {
				if err := u.remove(path); err != nil {
					return err
				}
			}
		case u.P.LogDir:
			if err := u.logs(path); err != nil {
				return err
			}
		case u.P.StateDir, u.P.Etc:
		default:
			if err := u.remove(path); err != nil {
				return err
			}
		}
	}
	if u.Opt.PurgeConfig {
		if err := u.remove(u.adminHome + "/.abox"); err != nil {
			return err
		}
	}
	if err := u.gatewayLogs(); err != nil {
		return err
	}

	if err := u.remove(box.WebStateDir(u.P)); err != nil {
		return err
	}
	// the probes' records describe this box's credentials: a reinstall must not show a removed key's last probe
	if !u.Opt.DryRun {
		if err := u.removeFile(apply.ProbesPath(u.P)); err != nil {
			return err
		}
		if dir := box.OutsideCatalog(u.P); dir != "" && Removable(u.S, u.P, u.Test, u.adminHome, dir) {
			if err := u.S.FS.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return u.remove(apply.HostcallExportsDir(u.P))
}

// accountStays: the account whose home path is still exists (its removal failed), and so its home stays with it.
func (u *Uninstall) accountStays(home string) bool {
	switch home {
	case u.P.Home:
		return u.Acct.exists(u.P.User)
	case u.devHome:
		return u.dev.exists(u.devName)
	default:
		return u.agents.exists(u.agentsName)
	}
}

// 6. the backups and the upgrade snapshots (the extensions' data went or stayed with them, 1b)
func (u *Uninstall) backups() error {
	finals, snapshots := engine.FinalBackups(u.P), UpgradeSnapshots(u.P)
	if u.Opt.PurgeData {
		for _, dir := range append([]string{finals, snapshots}, stateKept(u.P)...) {
			if err := u.remove(dir); err != nil {
				return err
			}
		}
	} else {
		for _, dir := range append([]string{finals, snapshots}, stateKept(u.P)...) {
			if u.existsFollowing(dir) {
				u.retained = append(u.retained, dir)
			}
		}
		if u.existsFollowing(finals) {
			u.info("kept the backups at %s (use --purge-data to remove)", finals)
		}
		if u.existsFollowing(snapshots) {
			u.info("kept the upgrade snapshots at %s (use --purge-data to remove)", snapshots)
		}
	}
	return nil
}

// 8. the retained record, before any package is removed, then the providers' groups
func (u *Uninstall) record() error {
	if err := u.retainedRecord(u.manifest.Secrets.Items); err != nil {
		return err
	}
	if !u.Opt.KeepAccount {
		u.removeProviderGroups()
	}
	return nil
}

// 9. packages and apt sources with provenance=created, then the configuration directory and systemd's reload
func (u *Uninstall) hostPackages() error {
	if err := u.packages(); err != nil {
		return err
	}

	if err := u.remove(u.P.Etc); err != nil {
		return err
	}
	// a failed reload is said and the uninstall goes on: its units' files are gone already
	if !u.would("systemctl", "daemon-reload") {
		if err := sys.Systemctl(u.Ctx, u.S.Runner, "daemon-reload"); err != nil {
			u.warn("%v", err)
		}
	}
	return nil
}

// 10. verify against what the manifest recorded
func (u *Uninstall) verify() error {
	if !u.Opt.DryRun {
		var left []string
		for _, path := range u.recorded {
			switch path {
			case "":
				continue
			case u.P.Home, u.agentsHome, u.devHome:
				if !u.Opt.KeepAccount && u.existsFollowing(path) {
					left = append(left, path)
				}
			case u.P.LogDir, u.P.StateDir, engine.FinalBackups(u.P), UpgradeSnapshots(u.P):
			default:
				if u.exists(path) {
					left = append(left, path)
				}
			}
		}
		if len(left) > 0 {
			u.warn("uninstall finished but these recorded paths still exist: %s", strings.Join(left, ", "))
		} else {
			u.info("verified: no installed artifacts remain")
		}
	}
	return nil
}

// readManifest reads the instance manifest strictly: a field read as empty would remove too little or the wrong thing.
func (u *Uninstall) readManifest() (*box.Instance, error) {
	data, err := u.S.FS.ReadFile(u.P.Instance)
	var in *box.Instance
	if err == nil {
		in, err = box.ReadInstance(data)
	}
	if err == nil && !in.Valid() {
		err = fmt.Errorf("schema %q version %d", in.Schema, in.SchemaVersion)
	}
	if err != nil {
		return nil, fmt.Errorf("%s exists but is not a valid %s manifest (%v), so nothing was removed", u.P.Instance, box.InstanceSchema, err)
	}
	return in, nil
}

func (u *Uninstall) retainedRecord(items []box.InstanceSecret) error {
	var creds []string
	for _, it := range items {
		if it.Name == "" || it.Provenance != box.ProvenanceCreated {
			continue
		}
		if u.Opt.KeepCredentials || u.keptCreds[it.Name] != "" {
			creds = append(creds, it.Name)
		}
	}
	var pkgs []box.InstancePackage
	var apt []box.InstanceAptSource
	if !u.Opt.PurgePackages {
		pkgs, apt = u.createdPackages(), u.createdAptSources()
	}
	if len(u.retained) == 0 && len(u.extData) == 0 && len(creds) == 0 && len(pkgs) == 0 && len(apt) == 0 {
		if !u.Opt.DryRun {
			if err := u.removeFile(u.P.Retained); err != nil {
				return err
			}
		}
		return u.remove(u.P.StateDir)
	}
	if u.Opt.DryRun {
		fmt.Fprintf(u.out(), "would write retained state: %s\n", u.P.Retained)
		kept := strings.Join(creds, " ")
		if kept == "" {
			kept = "none"
		}
		fmt.Fprintf(u.out(), "would keep credentials: %s\n", kept)
		var names []string
		for _, it := range pkgs {
			names = append(names, it.Name)
		}
		fmt.Fprintf(u.out(), "would keep packages: %s\n", strings.Join(names, " "))
		return nil
	}
	r := box.NewRetained(u.manifest.InstallID, u.S.Now().UTC().Format("2006-01-02T15:04:05Z"), nonEmpty(u.retained), creds, pkgs, apt)
	r.ExtensionData = slices.Compact(slices.Sorted(slices.Values(u.extData)))
	// the key mode the kept credentials were sealed with, so a reinstall that reuses them all records it again
	if key := u.manifest.Secrets.Key; key != nil && len(creds) > 0 {
		r.CredentialKey = *key
	}
	data, err := r.Marshal()
	if err != nil {
		return err
	}
	if err := u.S.FS.EnsureDir(u.P.StateDir, 0o755); err != nil {
		return err
	}
	uid, gid := 0, 0
	if u.Test {
		uid, gid = -1, -1
	}
	if err := u.S.FS.WriteFileAs(u.P.Retained, data, 0o644, uid, gid); err != nil {
		return fmt.Errorf("could not write %s: %w", u.P.Retained, err)
	}
	u.info("retained state recorded in %s", u.P.Retained)
	return nil
}
