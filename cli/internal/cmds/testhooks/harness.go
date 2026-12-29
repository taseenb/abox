//go:build aboxtesthooks

package testhooks

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// harnessSandboxKeys: the [Service] lines of a harness's unit that make its wall (account, groups, sandbox, hidden paths,
// the credentials' wall, runtime folder), which the privileged suite runs a stand-in with; not its program,
// environment, keys or limits.
var harnessSandboxKeys = []string{"User=", "Group=", "SupplementaryGroups=", "UMask=", "RuntimeDirectory", "NoNewPrivileges=",
	"PrivateTmp=", "PrivateDevices=", "Protect", "ReadWritePaths=", "InaccessiblePaths=", "TemporaryFileSystem=",
	"BindReadOnlyPaths=", "ProcSubset=", "Restrict", "LockPersonality=", "SystemCallArchitectures=",
	"CapabilityBoundingSet=", "AmbientCapabilities=", "RemoveIPC="}

// internalHarnessSandbox prints release harness ID's system unit's wall as the core renders it, from the extensions in
// EXTENSIONS, run as ACCOUNT (its home and group the account's): one property a line. With "make", it first makes the
// release's every harness's hidden folders in the home as an install does (ext.Catalog.HiddenFolders).
func internalHarnessSandbox() *cli.Command {
	const words = "EXTENSIONS ID ACCOUNT [make]"
	return cli.Simple(cli.Spec{
		Path:    []string{"internal", "harness-sandbox"},
		Args:    words,
		Summary: "a harness's unit's account and sandbox lines",
		Where:   cli.Anywhere,
		Hidden:  true,
		NoJSON:  true,
	}, func(ctx context.Context, e *cli.Env, args []string) (cli.Result, error) {
		if len(args) < 3 || len(args) > 4 || (len(args) == 4 && args[3] != "make") {
			return nil, flow.Usagef("usage: abox internal harness-sandbox " + words)
		}
		cat, problems := apply.CatalogAt(sys.OSFS{NoSync: true}, args[0], box.Paths{})
		if len(problems) > 0 {
			return nil, notAnAnswer(fmt.Errorf("the extensions: %s", strings.Join(problems, "; ")))
		}
		id := args[1]
		m := cat[id]
		if !ext.IsHarness(m) {
			return nil, notAnAnswer(fmt.Errorf("%s is not a release harness", id))
		}
		u, err := user.Lookup(args[2])
		if err != nil {
			return nil, notAnAnswer(err)
		}
		g, err := user.LookupGroupId(u.Gid)
		if err != nil {
			return nil, notAnAnswer(err)
		}
		if len(args) == 4 {
			if err := makeHiddenFolders(cat, u); err != nil {
				return nil, notAnAnswer(err)
			}
		}
		hidden := append(ext.HomePaths(u.HomeDir, cat.HiddenFrom(id)), cat.HiddenRun("", id)...)
		units, err := m.RenderAll(ext.RenderInput{Values: ext.Values{Home: u.HomeDir, UID: u.Uid}, Tree: "/opt/abox",
			Credstore: "/etc/credstore.encrypted", Sealed: func(string) bool { return false },
			Agents: ext.AgentsAccount{User: u.Username, Group: g.Name, AdminHome: "/nonexistent/admin", Hidden: hidden, Walled: true,
				Limits: box.UnitLimits{ServerMemory: "2G", ServerCPU: "100%", ServerTasks: "512"}}})
		if err != nil {
			return nil, notAnAnswer(err)
		}
		for _, name := range slices.Sorted(maps.Keys(units)) {
			if !strings.Contains(units[name], "\nGroup="+ext.HarnessGroup(id)+"\n") {
				continue
			}
			for _, line := range strings.Split(units[name], "\n") {
				if slices.ContainsFunc(harnessSandboxKeys, func(k string) bool { return strings.HasPrefix(line, k) }) {
					fmt.Fprintln(e.Out, line)
				}
			}
			return nil, nil
		}
		return nil, notAnAnswer(fmt.Errorf("%s renders no unit in %s", id, ext.HarnessGroup(id)))
	})
}

// makeHiddenFolders: the release's every harness's hidden folders in u's home, u's own, 0700, the missing ones only.
func makeHiddenFolders(cat ext.Catalog, u *user.User) error {
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	home, err := sys.OpenHome(u.HomeDir, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, p := range ext.HomePaths(u.HomeDir, cat.HiddenFolders()) {
		if err := home.MakeMissingDir(p, os.FileMode(0o700)); err != nil {
			return err
		}
	}
	return nil
}
