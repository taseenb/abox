package client

import (
	"context"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/configsync"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/ui"
)

// PullAfter: after a command that may change the box's config.json ran there from this machine (cli.Spec.PullsConfig:
// the model view, model set, harness default; abox ask's applied proposal), the client brings that file here as config
// sync would pull it (configsync.Pull), so its next status owes no sync: only when this machine keeps a copy for the box
// (it synced with it) and that copy has not changed since (else one line names config sync). The file comes from `abox
// config show` (the admin's own, read as the admin: no sudo).
func PullAfter(ctx context.Context, e *cli.Env, client *remote.Client, b remote.Box) {
	home := e.Getenv("HOME")
	if home == "" {
		return
	}
	if _, err := e.FS.Stat(configsync.ClientStateFile(home, b.Name)); err != nil {
		return
	}
	hint := e.BoxHint(b.Name) + "config sync"
	// captured, not decoded: config show prints the file itself and takes no --json
	out, err := client.Exec(ctx, e.Session, remote.Request{From: e, Box: b, Verb: []string{"config", "show"}, Mode: remote.ModeCapture})
	if err != nil {
		said(e, ui.Warn, "config.json was not brought here from the box: "+hint+" brings it")
		return
	}
	switch got, backup, err := configsync.Pull(e.FS, home, b.Name, out.Stdout, e.Now()); {
	case err != nil:
		said(e, ui.Warn, fmt.Sprintf("config.json was not brought here (%v): %s brings it", err, hint))
	case got == configsync.Brought && backup != "":
		said(e, ui.OK, "~/.abox/config.json brought up to date with the box (the copy it replaced: "+
			strings.Replace(backup, home, "~", 1)+")")
	case got == configsync.Brought:
		said(e, ui.OK, "~/.abox/config.json brought up to date with the box")
	case got == configsync.ChangedHere:
		said(e, ui.Warn, "~/.abox/config.json changed here too, so the box's was not brought here: "+hint)
	}
}

// said: one line of the client's own after the box's answer (on standard error under --json).
func said(e *cli.Env, m ui.Mark, words string) {
	if e.JSON {
		mark := "✓"
		if m == ui.Warn {
			mark = "!"
		}
		fmt.Fprintf(e.Err, "%s %s\n", mark, words)
		return
	}
	steps := e.Steps()
	steps.Say(m, words)
	steps.Close()
}
