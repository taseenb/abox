package apply

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// `config sync`: validate, load the firewall, deploy atomically, render every managed file, clone what is missing, converge the
// extensions, install the agent units, then one decision per core unit (SettleCore): restart, reload or nothing.

const (
	agentUnit = "abox-agentd.service"
	webUnit   = "abox-web.service"
)

func (b *Config) Apply(source string, dry bool) error {
	if info, err := b.S.FS.Stat(source); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("no admin configuration at %s. Run the installer first", source)
	}
	// read once, so what is validated is what is deployed (no mix with an edit saved meanwhile)
	data, err := b.S.FS.ReadFile(source)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", source, err)
	}
	if lines := b.Check(source, data); lines != nil {
		b.say(lines)
		return errors.New("config validation failed, so nothing was deployed")
	}
	layer, err := b.sourceAdmin(source)
	if err != nil {
		return err
	}
	prompts, warnings, err := b.sourcePrompts()
	if err != nil {
		return err
	}
	if dry {
		b.Info("dry run: nothing will be changed")
		p := &Plan{Source: source, BaseDigest: digestOf(data)}
		b.buildPlan(p, data, layer, prompts, warnings)
		b.PrintPlan(p)
		return nil
	}
	if b.Expect != "" && b.stale(b.Expect, data, layer, prompts) {
		return ErrStale
	}
	if layer != nil {
		if err := b.CheckScripts(layer.Files()); err != nil {
			return err
		}
	}
	h, err := b.prepareHarness(source, data, layer, prompts)
	if err != nil {
		return errors.New("the harness refused the configuration, so nothing was deployed")
	}
	return b.applyValidated(source, data, layer, prompts, h)
}

// Check lists what an apply of data would refuse before any change, as lines; nil when it would go on: the
// configuration's check, its extensions', then the engine's (a model that cannot run).
func (b *Config) Check(source string, data []byte) []string {
	doc, lines := box.CheckConfig(source, data)
	cfg := box.ConfigFrom(doc)
	if lines == nil {
		lines = CheckExtensions(b.S.FS, b.Src, b.P, source, cfg)
	}
	if lines == nil && b.ExtensionsCheck != nil {
		lines = b.ExtensionsCheck(cfg)
	}
	return lines
}

func (b *Config) Plan(source string) *Plan {
	p := b.PlanFor(source)
	b.PrintPlan(p)
	return p
}

func (b *Config) applyValidated(source string, data []byte, layer *AdminSet, prompts *box.PromptSet, h harnessRendered) (err error) {
	b.Started = true
	// before anything is deployed: no extension starts or changes without the table
	if err := b.ConvergeFirewall(); err != nil {
		return err
	}
	before := b.CoreBefore()
	config, _ := b.S.FS.ReadFile(b.P.ConfigDeployed)
	settled := false
	defer func() {
		if err != nil && !settled {
			b.OweCore(before)
		}
	}()

	if err := b.Deploy(source, data, b.P.ConfigDeployed); err != nil {
		return err
	}
	if layer != nil {
		if err := b.DeployAdmin(layer); err != nil {
			return err
		}
	}
	if prompts != nil {
		if err := b.DeployPrompts(prompts); err != nil {
			return err
		}
	} else if err := b.DropRefusedPrompts(); err != nil {
		return err
	}
	cfg := b.P.ConfigDeployed
	plugins := b.RenderedPlugins()
	var extFailed, mcpFailed *ExtensionsFailed
	if err := b.writeHarness(cfg, h); err != nil && !errors.As(err, &mcpFailed) {
		return err
	}
	if b.Extensions != nil {
		doc, ok := ConfigAt(b.S.FS, cfg)
		if !ok {
			return fmt.Errorf("cannot read %s", cfg)
		}
		// an extension's own failure leaves the core to settle for this configuration all the same; the apply fails
		// with it at the end
		if err := b.Extensions(doc); err != nil && !errors.As(err, &extFailed) {
			return err
		}
		if err := b.ConvergeAgain(cfg, plugins); err != nil && !errors.As(err, &mcpFailed) {
			return err
		}
		if err := b.providerEnvAgain(cfg); err != nil {
			return err
		}
	}
	if err := b.dropOtherHarnessFolders(); err != nil {
		return err
	}
	if err := b.ConvergeSkills(); err != nil {
		return err
	}
	// agent units are rendered again before the decision (a sealed key adds a credential line, a port moves both)
	if b.unitInstalled(agentUnit) {
		if err := b.InstallAgentUnits(); err != nil {
			return err
		}
	}
	if _, err := b.SettleCore(CoreSettle{Before: before, Config: config}); err != nil {
		return err
	}
	settled = true
	b.Info("config applied: %s -> %s", source, b.P.ConfigDeployed)
	if f := joinFailed(mcpFailed, extFailed); f != nil {
		return f
	}
	return nil
}

func (b *Units) UnitInstalled(unit string) bool { return b.unitInstalled(unit) }

func (b *Units) unitInstalled(unit string) bool {
	info, err := b.S.FS.Stat(filepath.Join(b.P.Systemd, unit))
	return err == nil && info.Mode().IsRegular()
}

func (b *Units) Restart(unit string) bool {
	// one that starts on use and does not run reads its inputs when its socket starts it
	if !b.unitInstalled(unit) || b.idleOnUse(unit) {
		return true
	}
	if err := b.Enable(unit, false); err != nil {
		b.Warn("%v. Run sudo abox doctor", err)
		return false
	}
	if sys.Systemctl(b.ctx(), b.S.Runner, "restart", unit) == nil {
		b.Info("%s restarted", unit)
		b.Restarted = append(b.Restarted, unit)
		return true
	}
	b.Warn("could not restart %s. Run sudo abox doctor", unit)
	return false
}

func (b *Units) Ensure(unit string) {
	// one that starts on use is its socket's to start
	if !b.unitInstalled(unit) || b.startsOnUse(unit) {
		return
	}
	if err := b.Enable(unit, false); err != nil {
		b.Warn("%v. Run sudo abox doctor", err)
		return
	}
	if sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", unit) != nil && sys.Systemctl(b.ctx(), b.S.Runner, "start", unit) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", unit)
	}
}

// Deploy keeps the previous copy as dest.bak.<UTC> when it differs.
func (b *Config) Deploy(source string, data []byte, dest string) error {
	if _, err := b.S.FS.Stat(filepath.Dir(dest)); errors.Is(err, fs.ErrNotExist) {
		if err := b.S.FS.EnsureDir(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
	}
	if info, err := b.S.FS.Stat(dest); err == nil && info.Mode().IsRegular() {
		if old, err := b.S.FS.ReadFile(dest); err == nil && bytes.Equal(old, data) {
			b.Info("deployed config is up to date: %s", dest)
			return nil
		}
		backup := dest + ".bak." + b.now().UTC().Format("20060102T150405Z")
		if err := b.S.FS.Remove(backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := b.S.FS.Link(dest, backup); err != nil {
			return fmt.Errorf("could not keep %s: %w", backup, err)
		}
		b.Info("previous deployed config saved as %s", backup)
		b.Backup = backup
		b.pruneDeployedBackups(dest)
	}
	uid, gid := -1, -1
	if b.Owners {
		uid, gid = 0, 0
	}
	if err := b.S.FS.WriteFileAs(dest, data, 0o644, uid, gid); err != nil {
		return fmt.Errorf("could not write %s: %w", dest, err)
	}
	b.Info("deployed %s -> %s", source, dest)
	return nil
}

const DeployedBackupsKept = 10

func (b *Config) pruneDeployedBackups(dest string) {
	entries, err := b.S.FS.ReadDir(filepath.Dir(dest))
	if err != nil {
		return
	}
	prefix := filepath.Base(dest) + ".bak."
	var stamps []string
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, prefix) && e.Type().IsRegular() {
			stamps = append(stamps, name)
		}
	}
	sort.Strings(stamps)
	for len(stamps) > DeployedBackupsKept {
		_ = b.S.FS.Remove(filepath.Join(filepath.Dir(dest), stamps[0]))
		stamps = stamps[1:]
	}
}

func (b *Box) now() time.Time {
	if b.S.Now != nil {
		return b.S.Now()
	}
	return time.Now()
}

// sortedLines is a document's lines as `jq -S .` prints them (keys by code point).
func sortedLines(data []byte) []string {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(box.Format(sortKeys(doc))), "\n"), "\n")
}

func sortKeys(v any) any {
	switch x := v.(type) {
	case *box.Object:
		keys := x.Keys()
		sort.Strings(keys)
		out := box.NewObject()
		for _, k := range keys {
			val, _ := x.Get(k)
			out.Set(k, sortKeys(val))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = sortKeys(e)
		}
		return out
	}
	return v
}

// slugs sort bytewise (the C locale).
func slugs(data []byte) []string {
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil
	}
	out := box.ConfigFrom(doc).RepoSlugs()
	sort.Strings(out)
	return out
}

func minus(a, b []string) []string {
	have := map[string]bool{}
	for _, s := range b {
		have[s] = true
	}
	var out []string
	for _, s := range a {
		if !have[s] {
			out = append(out, s)
		}
	}
	return out
}

// valueLines: a document's lines in jq -S form, or its raw lines when not JSON.
func valueLines(data []byte) []string {
	if lines := sortedLines(data); lines != nil {
		return lines
	}
	return strings.Split(string(data), "\n")
}
