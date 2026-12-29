package diag

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

type CycleOptions struct {
	DryRun, IgnorePause bool
	Repo, Thread        string
	Agents              box.AgentAccount
}

// Cycle is `abox run`: one daemon cycle in a transient unit as the service account, with --once.
func Cycle(ctx context.Context, s sys.Session, p box.Paths, root bool, opt CycleOptions) (int, error) {
	if info, err := s.FS.Stat(p.ConfigDeployed); err != nil || !info.Mode().IsRegular() {
		return 0, errors.New("the box has no deployed configuration. Run sudo abox config sync")
	}
	wrapper := filepath.Join(p.Tree, "bin", "agentd-wrapper")
	if !sys.Executable(wrapper) {
		return 0, errors.New("agentd is not installed. Run the installer again")
	}
	ab := apply.New(ctx, s, p, root)
	if opt.DryRun && !opt.IgnorePause && paused(s.FS, p) {
		return 0, fmt.Errorf("the box is on standby (%s), so a dry run would wait until it ends: add --ignore-pause", p.Paused)
	}
	fmt.Fprintf(sys.DetailsOf(s.Out), "   starting one agentd cycle as %s\n", p.User)
	res, err := s.Runner.Run(ctx, sys.Cmd{
		Name:   "systemd-run",
		Args:   CycleArgs(p, ab.Store.File, CycleCredentials(s.FS, p, ab.Keys()), opt),
		Stdin:  s.In,
		Stdout: s.Out,
		Stderr: s.Err,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			// Ctrl-C reached systemd-run too: 130 is the shell's $? for an interrupted command
			return 130, nil
		}
		return 0, err
	}
	return ExitStatus(res), nil
}

// paused is agentd's `existsSync(PAUSED_FILE)` (the STANDBY file). A dry run on standby would wait until it ends.
func paused(files sys.FS, p box.Paths) bool {
	_, err := files.Stat(p.Paused)
	return err == nil
}

// DeployedConfigError refuses a deployed config that is not JSON; a missing one is Cycle's to report.
func DeployedConfigError(files sys.FS, p box.Paths) error {
	data, err := files.ReadFile(p.ConfigDeployed)
	if err != nil {
		return nil
	}
	if _, err := box.ParseDoc(data); err != nil {
		return fmt.Errorf("the deployed configuration %s is not JSON. Run sudo abox config sync", p.ConfigDeployed)
	}
	return nil
}

// CycleCredentials: the providers' keys of the deployed configuration only (the admin's file is never read), every
// harness's, as agentd's unit loads them.
func CycleCredentials(files sys.FS, p box.Paths, keys box.Keys) []box.CredentialPair {
	return box.CredentialPairsOfAll(apply.ReadConfig(files, p.ConfigDeployed), keys, p.Credstore)
}

// CycleArgs: credentials go by file, so no credential value is in the command line. No repo host credential: the cycle
// is in the groups of the contracts' sockets, as agentd's unit is.
func CycleArgs(p box.Paths, credFile func(string) string, providers []box.CredentialPair, opt CycleOptions) []string {
	props := []string{"PrivateTmp=yes"} // tsx runs the compiled code that it finds in /tmp
	for _, c := range providers {
		if c.Name != "" {
			props = append(props, "LoadCredentialEncrypted="+c.Name+":"+c.File)
		}
	}
	props = append(props, "SupplementaryGroups="+ext.SvcGroup("trigger@1")+" "+ext.SvcGroup("repo-host@1")+" "+ext.SvcGroup("agent-harness@1"))
	exec := []string{filepath.Join(p.Tree, "bin", "agentd-wrapper")}
	if opt.DryRun {
		exec = append(exec, "--dry-run")
	}
	if opt.IgnorePause {
		exec = append(exec, "--ignore-pause")
	}
	if opt.Repo != "" {
		exec = append(exec, "--repo", opt.Repo)
	}
	if opt.Thread != "" {
		exec = append(exec, "--thread", opt.Thread)
	}
	if !opt.DryRun {
		exec = append(exec, "--once")
	}
	agents := opt.Agents
	if agents.User == "" {
		agents = box.AgentAccountOf(p, nil, nil)
	}
	t := sys.Transient{
		UID: p.User, GID: p.Group,
		Properties: props,
		Setenv: []string{
			"ABOX_TREE=" + p.Tree,
			"HOME=" + p.Home,
			"ABOX_AGENTD_CONFIG=" + p.ConfigDeployed,
			"ABOX_AGENTD_STATE=" + box.AgentdStateDir(p),
			"ABOX_AGENTD_WORKSPACE=" + agents.Workspace(),
			"ABOX_AGENTD_REPOS=" + box.ReposDir(p),
			box.WorkspaceSocketEnv + "=" + box.WorkspaceSocket,
			"ABOX_AGENTD_PROMPTS=" + p.Tree + "/config/prompts",
			"ABOX_AGENTD_PROMPT_OVERRIDES=" + p.Etc + "/prompts/run",
			"ABOX_AGENTD_STANDBY=" + p.Paused,
			"ABOX_SVC_DIR=" + p.Root + ext.SvcRoot,
			"NO_COLOR=1",
		},
		Exec: exec,
	}
	return sys.TransientArgs(t)
}

func ExitStatus(res sys.Result) int {
	if res.Signal != "" && res.ExitCode == -1 {
		return sys.SignalExit(res.Signal)
	}
	return res.ExitCode
}
