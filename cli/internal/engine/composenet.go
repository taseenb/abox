package engine

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The engine's side of an extension's network (ext/composenet.go): what refuses an install or a change, and the move of
// a running project onto its marked bridge.

// InstallRefusal says why m cannot be installed on cfg: its model cannot run or cannot be reached, or the box's Docker is
// too old for its Compose file; "" when it can.
func InstallRefusal(b *apply.Box, m *ext.Manifest, cfg *box.Config, options map[string]any) string {
	if reason := ModelRefusal(b, m, cfg, options); reason != "" || b == nil || m == nil {
		return reason
	}
	return cmp.Or(apply.OldDocker(b.Ctx, b.S.Runner, m), apply.LocalModel(b.Ctx, b.S.Runner, m, m.SelectModels(cfg, options, b.Cat, b.Keys())))
}

// localModelChosen says why the model that the new configuration gives the installed m cannot be reached; "" when it can,
// or when the deployed configuration gives the same one. An installed extension with such a model still converges, so an
// upgrade passes, and the doctor fails with the reason.
func (e *Extensions) localModelChosen(m *ext.Manifest, options map[string]any) string {
	if m == nil || m.ComposeProject() == "" || len(m.Models) == 0 {
		return ""
	}
	uses := m.SelectModels(e.config(), options, e.B.Cat, e.B.Keys())
	deployed := apply.ReadConfig(e.S.FS, e.P.ConfigDeployed)
	for i, u := range m.SelectModels(deployed, ext.ConfiguredOptions(m, deployed), e.B.Cat, e.B.Keys()) {
		if u.Resolved() != uses[i].Resolved() {
			return apply.LocalModel(e.Ctx, e.S.Runner, m, uses)
		}
	}
	return ""
}

// restarts: the units that the start restarts: the changed ones, those whose inputs changed, and all of m's when its
// Compose project was taken down.
func (e *Extensions) restarts(m *ext.Manifest, changed, inputs []string) ([]string, error) {
	if err := e.linkedPath(m); err != nil {
		return nil, err
	}
	down, err := e.takeDownUnmarked(m)
	if down {
		inputs = append(inputs, m.StartedUnits()...)
	}
	for _, u := range inputs {
		changed = ext.Add(changed, u)
	}
	return changed, err
}

// linkedPath refuses to start m's Compose project when a host path of its file is a symbolic link, or passes through one,
// below m's data folders: Docker would mount what the link names. No container can replace the data folder itself.
func (e *Extensions) linkedPath(m *ext.Manifest) error {
	for _, at := range m.ComposeSteps() {
		if info, err := e.S.FS.Lstat(e.P.Root + at); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link, and the Compose file of %s uses this path. A container may have made the link to reach another "+
				"path of the host, so the containers were not started. Look at it with sudo ls -l %s. If you did not make it, remove it with "+
				"sudo rm %s. Then run sudo abox config sync", at, m.Name, at, at)
		}
	}
	return nil
}

// takeDownUnmarked takes m's Compose project down when one of its networks is not on m's bridge: Compose 2.35 cannot
// move a running project to another network. The start that follows makes the network anew, on the bridge, so the next
// converge finds nothing to take down. The project's volumes stay. A container of somebody else on the network would keep
// it, so it is asked for first, while the project still runs.
func (e *Extensions) takeDownUnmarked(m *ext.Manifest) (bool, error) {
	project := m.ComposeProject()
	if project == "" {
		return false, nil
	}
	unmarked := func() ([]string, error) {
		networks, err := apply.ComposeNetworks(e.Ctx, e.S.Runner, project)
		return apply.Unmarked(m, networks), err
	}
	found, err := unmarked()
	if err != nil {
		return false, e.stopped(fmt.Errorf("the networks of the Compose project %s could not be read: %w. Check Docker with sudo systemctl "+
			"status docker, then run sudo abox config sync", project, err))
	}
	if len(found) == 0 {
		return false, nil
	}
	for _, network := range found {
		guests, err := apply.NetworkGuests(e.Ctx, e.S.Runner, network, project)
		if err != nil {
			return false, e.stopped(fmt.Errorf("the containers on the network %s could not be read: %w. Run sudo abox config sync again", network, err))
		}
		if len(guests) > 0 {
			return false, fmt.Errorf("the Compose project %s has to move to its own bridge, but the network %s also has the container %s, which is not "+
				"the project's. The project was not changed. Run %s, then sudo abox config sync", project, network,
				strings.Join(guests, " and the container "), "sudo docker network disconnect "+network+" "+
					strings.Join(guests, ", then sudo docker network disconnect "+network+" "))
		}
	}
	e.B.Info("the Compose project %s moves to its own bridge %s: it is taken down, then started again", project, m.ComposeBridge())
	if err = (&undoBox{e: e, id: m.ID}).ComposeDown(project); err == nil {
		found, err = unmarked()
	}
	if err == nil && len(found) > 0 {
		err = fmt.Errorf("the network %s is still there. Another container may use it", strings.Join(found, " "))
	}
	if err != nil {
		return false, e.stopped(fmt.Errorf("the Compose project %s could not be taken down to move to its own bridge: %w. Run sudo docker "+
			"compose -p %s down --remove-orphans, then sudo abox config sync", project, err, project))
	}
	return true, nil
}

func (b *undoBox) ComposeDown(project string) error {
	if !b.dockerUp() {
		b.e.B.Warn("Docker is not running, so the Compose project %s was not removed. Remove it later with docker compose -p %s down --remove-orphans", project, project)
		return nil
	}
	// its progress lines come on stderr, with its errors: shown only when the command fails
	var said bytes.Buffer
	res, err := b.e.S.Runner.Run(b.e.Ctx, sys.Cmd{Name: "docker", Args: []string{"compose", "-p", project, "down", "--remove-orphans"}, Stdout: io.Discard, Stderr: &said, Timeout: sys.TimeoutCaptured})
	if err != nil || !res.OK() {
		_, _ = said.WriteTo(b.e.S.Err)
	}
	if err != nil {
		return b.e.stopped(err)
	}
	if !res.OK() {
		return fmt.Errorf("docker compose -p %s down failed (exit %d)", project, res.ExitCode)
	}
	b.e.B.Info("Compose project %s taken down", project)
	return nil
}
