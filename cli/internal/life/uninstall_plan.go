package life

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
)

// What the uninstall shows: its plan (what goes, what stays) before the one question, then a line per phase and a
// summary; every other line is the details.

// shown is where the plan, the phases without Progress and the summary go; out() is the details' side of it.
func (u *Uninstall) shown() io.Writer { return u.S.Out }

// plan writes what the uninstall removes and keeps, from the manifest and the options, before anything changes.
func (u *Uninstall) plan() {
	o := u.Opt
	var removes, keeps []string
	var accounts []string
	for _, name := range []string{u.P.User, u.agentsName, u.devName, u.webName} {
		if name != "" && (name != u.P.User || u.recordsAccount) {
			accounts = append(accounts, name)
		}
	}
	switch {
	case len(accounts) == 0:
	case o.KeepAccount:
		keeps = append(keeps, named("the account", "the accounts", accounts)+", with their homes and the workspace")
		u.left = append(u.left, named("the account", "the accounts", accounts))
	default:
		removes = append(removes, named("the account", "the accounts", accounts)+", with their homes")
	}
	e := engine.NewExtensions(u.Ctx, u.Box, nil)
	state, _ := e.State()
	if ids := state.IDs(); len(ids) > 0 {
		removes = append(removes, named("the extension", "the extensions", ids))
	}
	removes = append(removes, fmt.Sprintf("the tool tree %s, the configuration %s and abox's %d units", u.P.Tree, u.P.Etc, len(u.manifest.Units)))
	if o.KeepCredentials {
		keeps = append(keeps, "every sealed credential (--keep-credentials)")
	} else {
		removes = append(removes, "the credentials abox sealed, but those kept with an extension's data")
	}
	for _, it := range u.manifest.Secrets.Items {
		if it.Name != "" && it.Provenance != box.ProvenanceCreated {
			keeps = append(keeps, "the credentials abox found shared or adopted")
			u.left = append(u.left, "the credentials abox found shared or adopted")
			break
		}
	}
	if len(state) > 0 || len(e.KeptRecords()) > 0 {
		if o.PurgeData {
			removes = append(removes, "the extensions' data and their credentials")
		} else {
			keeps = append(keeps, "the extensions' data and their credentials (revoke those where they were made)")
		}
	}
	finals, snapshots := engine.FinalBackups(u.P), UpgradeSnapshots(u.P)
	if u.existsFollowing(finals) || u.existsFollowing(snapshots) {
		purgeOr(o.PurgeData, &removes, &keeps, "the backups "+finals+" and the upgrade snapshots "+snapshots)
	}
	logs := "the logs " + u.P.LogDir
	if gw := box.GatewayLogDir(u.P); u.existsFollowing(gw) {
		logs += " and " + gw
	}
	purgeOr(o.PurgeLogs, &removes, &keeps, logs)
	if u.adminHome != "" {
		config := u.adminHome + "/.abox"
		purgeOr(o.PurgeConfig, &removes, &keeps, "the admin's configuration "+config)
		if !o.PurgeConfig && u.existsFollowing(config) {
			u.left = append(u.left, "the admin's configuration "+config)
		}
	}
	// the packages an extension's removal takes are its own, not these
	theirs := map[string]bool{}
	for _, id := range state.IDs() {
		for _, pkg := range state[id].All().Packages {
			theirs[pkg.Name] = pkg.Provenance == box.ProvenanceCreated
		}
	}
	var pkgs []string
	for _, it := range u.createdPackages() {
		if !theirs[it.Name] {
			pkgs = append(pkgs, it.Name)
		}
	}
	if len(pkgs) > 0 {
		purgeOr(o.PurgePackages, &removes, &keeps, "the packages abox installed: "+words(pkgs))
		if !o.PurgePackages {
			u.left = append(u.left, "the packages abox installed")
		}
	}
	if !o.KeepAccount {
		if clones := u.workspaceEntries(); len(clones) > 0 {
			wsHome, _ := u.workspaceOwner()
			what := fmt.Sprintf("%d workspace clone(s) in %s/workspace: %s", len(clones), wsHome, words(clones))
			if o.KeepWorkspace != "" {
				what += ", copied to " + o.KeepWorkspace + " first"
			}
			removes = append(removes, what)
		}
	}
	if work := u.planPersonWork(); work != "" {
		removes = append(removes, work)
	}
	w := u.shown()
	fmt.Fprintln(w, "Uninstall plan")
	for _, r := range removes {
		fmt.Fprintf(w, "  remove  %s\n", r)
	}
	for _, k := range keeps {
		fmt.Fprintf(w, "  keep    %s\n", k)
	}
}

func purgeOr(purge bool, removes, keeps *[]string, what string) {
	if purge {
		*removes = append(*removes, what)
	} else {
		*keeps = append(*keeps, what)
	}
}

// named: "the extension a", or "the extensions a, b and c".
func named(one, many string, l []string) string {
	if len(l) == 1 {
		return one + " " + l[0]
	}
	return many + " " + words(l)
}

// words: a, b and c.
func words(l []string) string {
	if len(l) < 2 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}

// confirm asks the one question when there is a terminal and no --yes (a yes stands for --yes), then refuses what
// still needs one: the workspace clones, the person's work folders and --purge-data.
func (u *Uninstall) confirm() error {
	if !u.Opt.Yes && u.Ask != nil {
		ok, err := u.Ask()
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("nothing was uninstalled or changed")
		}
		u.Opt.Yes = true
	}
	if u.Opt.PurgeData && !u.Opt.Yes {
		return errors.New("--purge-data deletes the extensions' data, the backups and the upgrade snapshots. Run the command again with --yes to confirm")
	}
	if !u.Opt.KeepAccount && u.Opt.KeepWorkspace == "" && !u.Opt.Yes && len(u.workspaceEntries()) > 0 {
		return errors.New("the workspace clones are not removed without confirmation. Run the command again with --yes or --keep-workspace DIR")
	}
	return u.refusePersonWork()
}

// phase runs do as one step: a spinner with words while it runs, then done's line ("" none), or "words failed".
func (u *Uninstall) phase(words string, done func() string, do func() error) func() error {
	return func() error {
		if u.Opt.DryRun {
			return do()
		}
		var err error
		runStep(u.Progress, u.shown(), words, func() (bool, string) {
			if err = do(); err != nil {
				return false, words + " failed"
			}
			return true, done()
		})
		return err
	}
}

func say(s string) func() string { return func() string { return s } }

// summary: what is left: the retained record and the command that removes it, then what that command leaves (u.left).
func (u *Uninstall) summary() {
	w := u.shown()
	if !u.exists(u.P.Retained) {
		if len(u.left) > 0 {
			fmt.Fprintf(w, "abox is uninstalled. What stays: %s.\n", strings.Join(u.left, "; "))
			return
		}
		fmt.Fprintln(w, "abox is uninstalled. Nothing of it is left.")
		return
	}
	fmt.Fprintf(w, "abox is uninstalled. What it kept is listed in %s.\n", u.P.Retained)
	fmt.Fprintln(w, "Next: to delete it, run sudo ./uninstall.sh --purge-retained in a release tree (the abox command is gone).")
	if len(u.left) > 0 {
		fmt.Fprintf(w, "That command leaves %s.\n", strings.Join(u.left, "; "))
	}
}

// removedExtensions: the extensions' phase's line, none when there were none.
func (u *Uninstall) removedExtensions(ids []string) func() string {
	return func() string {
		if len(ids) == 0 {
			return ""
		}
		return "Removed " + named("the extension", "the extensions", ids)
	}
}

// installedIDs: the extensions the manifest records.
func (u *Uninstall) installedIDs() []string {
	state, _ := engine.NewExtensions(u.Ctx, u.Box, nil).State()
	return state.IDs()
}
