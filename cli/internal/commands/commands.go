// Package commands wires every command group into one registry, for the binary and cmd/abox-docs.
package commands

import (
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/cmds/admin"
	"github.com/taseenb/abox/cli/internal/cmds/askcmd"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/config"
	"github.com/taseenb/abox/cli/internal/cmds/creds"
	"github.com/taseenb/abox/cli/internal/cmds/daemon"
	"github.com/taseenb/abox/cli/internal/cmds/deploy"
	"github.com/taseenb/abox/cli/internal/cmds/diag"
	"github.com/taseenb/abox/cli/internal/cmds/docscmd"
	"github.com/taseenb/abox/cli/internal/cmds/extcmd"
	"github.com/taseenb/abox/cli/internal/cmds/gatewaycmd"
	"github.com/taseenb/abox/cli/internal/cmds/harnesscmd"
	"github.com/taseenb/abox/cli/internal/cmds/history"
	lifecmd "github.com/taseenb/abox/cli/internal/cmds/life"
	"github.com/taseenb/abox/cli/internal/cmds/logs"
	"github.com/taseenb/abox/cli/internal/cmds/meta"
	"github.com/taseenb/abox/cli/internal/cmds/people"
	"github.com/taseenb/abox/cli/internal/cmds/probe"
	"github.com/taseenb/abox/cli/internal/cmds/project"
	"github.com/taseenb/abox/cli/internal/cmds/prompts"
	"github.com/taseenb/abox/cli/internal/cmds/pushcmd"
	"github.com/taseenb/abox/cli/internal/cmds/repos"
	"github.com/taseenb/abox/cli/internal/cmds/secretcmd"
	"github.com/taseenb/abox/cli/internal/cmds/self"
	"github.com/taseenb/abox/cli/internal/cmds/sessioncmd"
	"github.com/taseenb/abox/cli/internal/cmds/skillscmd"
	"github.com/taseenb/abox/cli/internal/cmds/task"
	"github.com/taseenb/abox/cli/internal/cmds/webcmd"
	"github.com/taseenb/abox/cli/internal/remote"
)

// New: every command group of the release, in help's order.
func New(rc *remote.Client) *cli.Registry {
	reg := cli.NewRegistry()
	meta.Register(reg)
	client.RegisterBoxes(reg)
	deploy.Register(reg, rc)
	self.Register(reg, deploy.UpgradeBox(rc))
	webcmd.Register(reg, rc)
	docscmd.Register(reg)
	client.RegisterDisconnect(reg, rc)
	client.RegisterSudo(reg)
	daemon.Register(reg)
	task.Register(reg)
	admin.Register(reg)
	logs.Register(reg)
	history.Register(reg)
	config.Register(reg, rc)
	extcmd.Register(reg, rc)
	harnesscmd.Register(reg)
	skillscmd.Register(reg, rc)
	prompts.Register(reg, rc)
	repos.Register(reg, rc)
	project.Register(reg)
	people.Register(reg)
	creds.Register(reg)
	registerBoxVerbs(reg, append(diag.Commands(), lifecmd.Commands()...)...)
	askcmd.Register(reg, rc, client.PullAfter)
	probe.Register(reg)
	secretcmd.Register(reg, rc)
	gatewaycmd.Register(reg)
	gatewaycmd.RegisterDraft(reg)
	pushcmd.Register(reg, rc)
	sessioncmd.Register(reg, rc)
	return reg
}
