package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extsetup"
	"github.com/taseenb/abox/cli/internal/extsetup/setupcli"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/ui"
)

// The install's question for each extension the tree adds that declares a setup: asked when no flag gave that
// extension's options or credentials and the box reports it not connected (auth status's not_connected, the engine's
// NotConnected); yes walks its declared setup on the box (extsetup), its words the extension's. An extension that
// declares none is not asked.

// declaredSetups: the manifests of the extensions the tree adds that declare a setup's question, whose options and
// credentials no flag gave, by id.
func declaredSetups(r *installRequest, tree remote.Tree) []*ext.Manifest {
	var out []*ext.Manifest
	for _, id := range tree.ExtensionIDs() {
		data, ok := tree.File("extensions/" + id + "/extension.json")
		if !ok {
			continue
		}
		m, err := ext.Parse(data, "")
		if err != nil || m.ID != id || m.Setup == nil || m.Setup.Question == "" || flagsGive(r, m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// flagsGive: an --option ID.KEY or a --credential the extension declares was given, so the person chose already.
func flagsGive(r *installRequest, m *ext.Manifest) bool {
	for _, o := range r.options {
		if key, _, _ := strings.Cut(strings.TrimSpace(o), "="); strings.HasPrefix(key, m.ID+".") {
			return true
		}
	}
	for _, c := range r.credentials {
		if name, _, _ := strings.Cut(strings.TrimSpace(c), "="); declared(m, name) {
			return true
		}
	}
	return false
}

// withSetups keeps the declared setups the box reports not connected.
func (st *boxState) withSetups(ms []*ext.Manifest) {
	for _, m := range ms {
		if st.known && st.notConnected[m.ID] != "" {
			st.setups = append(st.setups, m)
		}
	}
}

// setupStep: the next step that connects m: its setup command.
func setupStep(hint string, m *ext.Manifest) NextStep {
	return NextStep{hint + m.SetupCommand(), "connect the box to " + m.Name + " (" + m.Setup.Title + ")"}
}

// offerDeclared asks m's setup question on a terminal: yes walks its setup on the box; no, no terminal or a cancel
// names its command for later.
func (d *deploy) offerDeclared(ctx context.Context, e *cli.Env, box remote.Box, m *ext.Manifest) {
	later := "Run " + e.BoxHint(box.Name) + m.SetupCommand() + " later."
	yes := true
	if !cli.CanAsk(e) || d.form(ctx, e, m.Setup.Title, ui.Field{Label: m.Setup.Question, Confirm: &yes}) != nil || !yes {
		fmt.Fprintln(e.Out, later)
		return
	}
	b := &setupcli.Box{Client: d.client, Env: e, Box: box, ID: m.ID, Ask: d.ask}
	v, err := b.Load(ctx)
	if err == nil {
		err = (&extsetup.Flow{View: v, D: b, Out: e.Out, Err: e.Err}).Run(ctx)
	}
	var exit *flow.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.Code == 130:
		fmt.Fprintln(e.Out, later)
	default:
		fmt.Fprintf(e.Err, "abox: %v\n", err)
		fmt.Fprintln(e.Out, later)
	}
}

// offerRepos offers the repositories' wizard once the setups were asked: only to a box with no repository (a re-install
// keeps the admin's), and only when its repo host is connected, else it names the command that connects it.
func (d *deploy) offerRepos(ctx context.Context, e *cli.Env, box remote.Box, tree remote.Tree, state boxState, self string) {
	hint := e.BoxHint(box.Name)
	if n := d.boxRepos(ctx, e, box); n > 0 {
		fmt.Fprintf(e.Out, "The box has %d repositor%s (%srepos list). Add another with %srepos add\n", n, plural(n, "y", "ies"), hint, hint)
		return
	}
	if len(state.notConnected) > 0 { // a setup may have connected it since
		state = d.readState(ctx, e, box)
	}
	for id, connect := range state.notConnected {
		data, _ := tree.File("extensions/" + id + "/extension.json")
		m, err := ext.Parse(data, "")
		if err != nil {
			continue
		}
		if _, host := m.Provides[ext.RepoHostContract]; host {
			fmt.Fprintln(e.Out, connectFirst(m.Name, hint+strings.TrimPrefix(connect, "sudo abox "), hint))
			return
		}
	}
	reposLoop(ctx, e, e.Prompt, self, hint, "-b", box.Name, "repos", "add")
}

func declared(m *ext.Manifest, credential string) bool {
	_, ok := m.Credentials[credential]
	return ok
}
