package apply

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// ConvergeHarnessFiles renders the configuration at source with its harness, checks it (prepareHarness) and writes it.
func (b *Harness) ConvergeHarnessFiles(source string) error {
	text, err := b.S.FS.ReadFile(source)
	if err != nil {
		b.Warn("cannot read %s", source)
		return ErrSaid
	}
	h, err := b.prepareHarness(source, text, nil, nil)
	if err != nil {
		return err
	}
	return b.writeHarness(source, h)
}

// prepareHarness renders the configuration with the admin tree and prompts (nil: deployed copies) and checks it as its
// write will be: warnings said; problems, a refused path or a failed smoke said and ErrSaid. Nothing is written: the
// apply asks it before deploying anything.
func (b *Harness) prepareHarness(source string, text []byte, set *AdminSet, prompts *box.PromptSet) (harnessRendered, error) {
	h, err := b.harnessRenderOf(source, text, set, prompts)
	for _, w := range h.Warnings {
		b.Warn("%s", w)
	}
	if err != nil {
		b.Warn("%v", err)
		return h, ErrSaid
	}
	for _, r := range h.all() {
		if r.Err != nil {
			b.Warn("%v", r.Err)
			return h, ErrSaid
		}
		dir := HarnessConfigDir(b.P, r.ID)
		if _, err := b.PlanHarnessFiles(dir, r.R, r.Targets); err != nil {
			b.Warn("%s", h.said(r, err.Error()))
			return h, ErrSaid
		}
		// the candidate is checked before the swap: a refused one leaves the live folder as it was
		if err := b.smokeCandidate(r.ID, dir, r.R); err != nil {
			return h, err
		}
	}
	return h, nil
}

// writeHarness writes provider-env, then each prepared render into its harness's config folder, and records what each
// unit reads at start, so SettleCore restarts it when those bytes changed. The agents' MCP servers are every harness's:
// placed once, after the first render's files.
func (b *Harness) writeHarness(source string, h harnessRendered) error {
	if err := b.writeProviderEnv(source); err != nil {
		return err
	}
	var failed *ExtensionsFailed
	var changed []mcpPlacement
	for i, r := range h.all() {
		f, err := b.WriteHarnessFiles(HarnessConfigDir(b.P, r.ID), r.R, r.Targets)
		if err != nil {
			b.Warn("%s", h.said(r, err.Error()))
			return ErrSaid
		}
		if i == 0 {
			// a server's extension that failed its placement fails alone (the apply goes on and fails with it at the end)
			if changed, err = b.placeMCPServers(r.MCP); err != nil && !errors.As(err, &failed) {
				b.Warn("%v", err)
				return ErrSaid
			}
		}
		switch held := mcpHeldAtStart(r.R, changed); {
		case held && r.ID == h.ID:
			b.ServerOwed = true
		case held && r.Unit != "":
			b.HarnessesOwed = append(b.HarnessesOwed, r.Unit)
		}
		for _, n := range f.Notes {
			b.Info("%s: %s", r.ID, n)
		}
		if err := b.Record(func(in *box.Instance) error { return ext.SetHarnessRestart(in, r.ID, restartPaths(r.R)) }); err != nil {
			return err
		}
	}
	if failed != nil {
		return failed
	}
	return nil
}

// restartPaths: the render's restart paths, else the whole folder (".").
func restartPaths(r HarnessRender) []string {
	if len(r.Restart) > 0 {
		return r.Restart
	}
	return []string{"."}
}

// writeProviderEnv writes each harness's provider-env (providerEnvs: the default's, which agentd reads too, then each
// other harness's own), removing a stale one recorded elsewhere: an old one in a harness's folder (and the folder if
// left empty), or the own one of a harness no longer held or now the default.
func (b *Harness) writeProviderEnv(source string) error {
	cfg, ok := ConfigAt(b.S.FS, source)
	if !ok {
		return fmt.Errorf("cannot read %s", source)
	}
	envs := b.providerEnvs(cfg)
	for _, e := range envs {
		if err := b.WriteRoot(e.path, e.body, 0o444); err != nil {
			return err
		}
	}
	name := filepath.Base(box.ProviderEnvFile(b.P))
	var stale []string
	if in, err := box.LoadInstance(b.S.FS, b.P.Instance); err == nil {
		for _, f := range in.Files {
			base, dir := filepath.Base(f.Path), filepath.Dir(f.Path)
			kept := slices.ContainsFunc(envs, func(e providerEnv) bool { return e.path == f.Path })
			if !kept && (base == name && filepath.Dir(dir) == b.P.Etc || strings.HasPrefix(base, name+".") && dir == b.P.Etc) {
				stale = append(stale, f.Path)
			}
		}
	}
	for _, old := range stale {
		b.remove(old)
		if filepath.Dir(old) != b.P.Etc {
			_ = b.S.FS.Remove(filepath.Dir(old)) // only when empty
		}
	}
	return b.Record(func(in *box.Instance) error {
		for _, old := range stale {
			in.RemoveFile(old)
		}
		for _, e := range envs {
			in.AddFile(e.path, "file", "")
		}
		return nil
	})
}

func (b *Box) providerEnvBody(cfg *box.Config, id string) []byte {
	lines, _ := box.EnvBody(cfg, b.catalogOf(id), b.Keys())
	var body bytes.Buffer
	for _, l := range lines {
		body.WriteString(l + "\n")
	}
	return body.Bytes()
}

// ConvergeAgain renders again when the extensions' convergence changed the recorded plugins after the render, so the
// server's restart follows the files.
func (b *Harness) ConvergeAgain(source string, before []string) error {
	if slices.Equal(before, b.RenderedPlugins()) {
		return nil
	}
	return b.ConvergeHarnessFiles(source)
}

// providerEnvAgain rewrites the provider-envs after the extensions' convergence, which may have installed the harness
// naming the providers' variables (the first write left them out). Each harness's unit runs with the first write's
// bytes; its record says so, and SettleCore restarts it for the new ones.
func (b *Harness) providerEnvAgain(source string) error {
	cfg, ok := ConfigAt(b.S.FS, source)
	if !ok {
		return fmt.Errorf("cannot read %s", source)
	}
	same := true
	for _, e := range b.providerEnvs(cfg) {
		if now, _ := b.S.FS.ReadFile(e.path); bytes.Equal(now, e.body) {
			continue
		}
		same = false
		unit := b.HarnessUnit()
		if e.id != "" {
			unit = harnessUnitOf(b.S.FS, b.P, e.id)
		}
		if unit != "" {
			b.RecordCoreUnit(unit)
		}
	}
	if same {
		return nil
	}
	return b.writeProviderEnv(source)
}

// dropOtherHarnessFolders removes a release harness's config folder when it is none of the box's harnesses (the
// default and the installed ones, HarnessesAt), with its records (an add or a swap back renders it again; its data lives
// elsewhere). Nothing goes when the box's harness cannot be read.
func (b *Harness) dropOtherHarnessFolders() error {
	keep := HarnessesAt(b.S.FS, b.P)
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if len(keep) == 0 || err != nil {
		return nil
	}
	for _, id := range box.HarnessIDs() {
		dir := HarnessConfigDir(b.P, id)
		if slices.Contains(keep, id) {
			continue
		}
		var recorded []string
		for _, f := range in.Files {
			if strings.HasPrefix(f.Path, dir+string(filepath.Separator)) {
				recorded = append(recorded, f.Path)
			}
		}
		if len(recorded) == 0 {
			continue
		}
		if err := b.S.FS.RemoveAll(dir); err != nil {
			return err
		}
		b.Info("removed %s, which held the rendered configuration of %s. Switching back renders it again", dir, id)
		if err := b.Record(func(in *box.Instance) error {
			for _, p := range recorded {
				in.RemoveFile(p)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
