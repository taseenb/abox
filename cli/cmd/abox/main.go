// Command abox is the abox CLI: one binary for the laptop and the box.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/cmds/client"
	"github.com/taseenb/abox/cli/internal/cmds/daemon"
	"github.com/taseenb/abox/cli/internal/commands"
	"github.com/taseenb/abox/cli/internal/remote"
)

func newClient(env *cli.Env) *remote.Client {
	return remote.NewClient(remote.NewResolver(env.FS, env.Getenv))
}

func newRegistry(rc *remote.Client) *cli.Registry {
	reg := commands.New(rc)
	registerTestHooks(reg)
	return reg
}

func newEnv() (*cli.Env, *remote.Client) {
	env := cli.OSEnv()
	testEnv(env)
	rc := newClient(env)
	if sudoAgentOn() {
		rc.UseKeeper(remote.NewAgentKeeper(env.Getenv, rc.Resolver()))
	}
	client.Install(env, rc)
	daemon.InstallAudit(env)
	return env, rc
}

// stopSignals end a command like Ctrl-C; SIGHUP too: Go's default would leave ssh holding the tunnel's port.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

func stopContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), stopSignals...)
}

func main() {
	ctx, stop := stopContext()
	env, rc := newEnv()
	code := cli.Run(ctx, newRegistry(rc), os.Args[1:], env)
	stop()
	os.Exit(code)
}
