package life

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// TmpfilesConf makes /run/abox-svc and a 0750 folder per first-party contract at each boot.
const TmpfilesConf = "/usr/lib/tmpfiles.d/abox.conf"

// HarnessRunConf makes each release harness's /run/ID at each boot, before any unit starts: each harness's units hide
// the other harnesses' (InaccessiblePaths=- skips a path missing when a unit starts). Root's 0700 until the harness's
// unit starts and takes it (RuntimeDirectory=).
const HarnessRunConf = "/usr/lib/tmpfiles.d/abox-harnesses.conf"

// providerView makes the providers' and the harnesses' groups and applies the tmpfiles.d files before the core's units
// start; idempotent and recorded, so the uninstall removes them.
func (v *Services) providerView() error {
	var ours []string
	for _, g := range ext.CoreGroups() {
		if _, members, ok := sys.LookupGroup(v.ctx(), v.S.Runner, g); ok {
			if !slices.Contains(ext.ProviderGroups, g) {
				continue // a member of a harness's group gains nothing: only a process's own group opens another's
			}
			if ours == nil {
				ours = v.accounts()
			}
			for _, m := range sys.OtherMembers(members, ours...) {
				v.Box.Warn("the group %s holds %s, not an account of abox's. Each member can read the providers' sockets. Run sudo gpasswd -d %s %s to remove it",
					g, m, m, g)
			}
			continue
		}
		if !(sys.Accounts{R: v.S.Runner}).AddGroup(v.ctx(), g, v.S.Err) {
			return fmt.Errorf("groupadd --system %s failed", g)
		}
		v.Box.Info("created the group %s", g)
	}
	data, err := v.S.FS.ReadFile(filepath.Join(v.Src, "systemd", "abox.tmpfiles"))
	if err != nil {
		return fmt.Errorf("could not read the tree's tmpfiles.d file: %w", err)
	}
	for _, f := range []struct {
		conf string
		data []byte
	}{{TmpfilesConf, data}, {HarnessRunConf, harnessRunConf()}} {
		if err := v.tmpfiles(v.P.Root+f.conf, f.data); err != nil {
			return err
		}
	}
	return v.Inst.Edit(func(in *box.Instance) error {
		in.AddPath(v.P.Root+ext.SvcRoot, "dir")
		return nil
	})
}

// tmpfiles writes conf when it differs, records it and applies it.
func (v *Services) tmpfiles(conf string, data []byte) error {
	if old, err := v.S.FS.ReadFile(conf); err != nil || !bytes.Equal(old, data) {
		if err := v.S.FS.EnsureDir(filepath.Dir(conf), 0o755); err != nil {
			return err
		}
		if err := v.Box.WriteRoot(conf, data, 0o644); err != nil {
			return err
		}
	}
	if err := v.Inst.Edit(func(in *box.Instance) error {
		in.AddFile(conf, "file", "")
		return nil
	}); err != nil {
		return err
	}
	res, err := v.S.Runner.Run(v.ctx(), sys.Cmd{Name: "systemd-tmpfiles", Args: []string{"--create", filepath.Base(conf)},
		Stdout: v.S.Out, Stderr: v.S.Err, Timeout: sys.TimeoutSystemctl})
	if err != nil || !res.OK() {
		return fmt.Errorf("systemd-tmpfiles --create %s failed", filepath.Base(conf))
	}
	return nil
}

// harnessRunConf: HarnessRunConf's text, a line per release harness ("-": an existing folder keeps its owner).
func harnessRunConf() []byte {
	var b strings.Builder
	b.WriteString("# abox's harnesses' runtime folders, written by abox: each harness's units hide the others', so each is made\n" +
		"# at boot before any unit starts.\n")
	for _, id := range box.HarnessIDs() {
		fmt.Fprintf(&b, "d /run/%s 0700 - - -\n", id)
	}
	return []byte(b.String())
}

// accounts: the names of abox's accounts, the recorded ones and the service account's (with its agents' default).
func (v *Services) accounts() []string {
	names := []string{v.P.User, v.P.User + box.AgentSuffix}
	if in, err := v.Inst.Read(); err == nil {
		names = append(names, in.Account.Name, in.AgentAccount.Name, in.WebAccount.Name)
	}
	return names
}

// removeProviderGroups deletes the providers' groups; one holding an account not abox's is kept. Failures are warnings.
func (u *Uninstall) removeProviderGroups() {
	for _, g := range ext.CoreGroups() {
		_, members, ok := sys.LookupGroup(u.Ctx, u.S.Runner, g)
		if !ok {
			continue
		}
		if left := sys.OtherMembers(members, u.P.User, u.agentsName, u.devName, u.webName); len(left) > 0 {
			u.warn("kept the group %s: %s still in it (sudo groupdel %s once it is not)", g, sayIn(left), g)
			continue
		}
		if u.Opt.DryRun {
			fmt.Fprintf(u.out(), "would: groupdel %s\n", g)
			continue
		}
		if ok, out := (sys.Accounts{R: u.S.Runner}).DeleteGroup(u.Ctx, g); !ok {
			u.warn("groupdel %s failed: %s", g, strings.TrimSpace(out))
			continue
		}
		u.info("removed the group %s", g)
	}
}

func sayIn(names []string) string {
	if len(names) == 1 {
		return names[0] + " is"
	}
	return strings.Join(names, ", ") + " are"
}
