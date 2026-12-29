// Package creds holds the credential verbs (`auth`, `provider`, `model`), which share staging, probe gating,
// acquisition and reload.
//
// A secret travels as a secret.Secret from where it is read to systemd-creds' stdin; never an argument, an environment
// variable, a file of ours or an output. A probe runs in a transient unit that alone can decrypt the credential.
package creds

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

const noModelHint = "Run sudo abox model set default <provider/model> to set one"

type World struct {
	ctx                  context.Context
	e                    *flow.Env
	p                    box.Paths
	store                *sys.Credstore
	ab                   *apply.Box
	extFailed            []string // the extensions the last apply's step left failed (the core applied)
	src                  *sys.SecretSource
	seedModel, seedSmall *string
	// term: the terminal the installer's picker runs on (nil: typed questions)
	term *terminal
	// given: the credentials the installer sealed just before an acquisition (--credential's)
	given []string

	locked    bool
	restarted []string
	// deferred: units whose restart waits for the runs in flight
	deferred []string
	applied  *bool
	// applyPaths: the paths with the service account (its home), as the last config sync looked them up
	applyPaths *box.Paths
	// harness: the harness beside the default whose models the model verbs act on (ForHarness); "": the default's
	harness string
}

func open(ctx context.Context, e *flow.Env) (*World, error) {
	p, err := e.BoxPaths(ctx, false)
	if err != nil {
		return nil, err
	}
	w := newWorld(ctx, e, p)
	if e.Progress == nil { // a converted command's own lines say the state its change leaves
		e.WarnNoModel(p)
	}
	return w, nil
}

func Open(ctx context.Context, e *flow.Env) (*World, error) { return open(ctx, e) }

func (w *World) Locked() { w.locked = true }

func (w *World) RecordProbes() { w.ab.RecordProbes = true }

func (w *World) Values(src *sys.SecretSource) { w.src = src }

func (w *World) Restarted() []string { return append([]string{}, w.restarted...) }

func (w *World) Applied() (ran, ok bool) {
	if w.applied == nil {
		return false, false
	}
	return true, *w.applied
}

func (w *World) Store() *sys.Credstore { return w.store }

func (w *World) info(format string, args ...any) {
	fmt.Fprintf(sys.DetailsOf(w.e.Out), "   %s\n", fmt.Sprintf(format, args...))
}

func (w *World) warn(format string, args ...any) {
	w.e.Warnf(format, args...)
}

func (w *World) load(path string) error {
	if path == "" {
		return nil
	}
	src, err := sys.LoadSecretSource(w.e.FS, w.e.In, path)
	if err != nil {
		return err
	}
	w.src = src
	return nil
}

func (w *World) forget() { w.src.Forget() }

// sealedBefore says a credential was sealed before this acquisition (said once for one the installer just sealed).
func (w *World) sealedBefore(name string) {
	if !slices.Contains(w.given, name) {
		w.info("%s is already sealed", name)
	}
}

// ForHarness: the model verbs act on harness id's models, with its catalog and its sign-in; "" and the
// default harness act on the default's.
func (w *World) ForHarness(id string) {
	w.harness = ""
	if id != "" && id != w.boxConfig().Harness {
		w.harness = id
	}
}

// boxConfig: the box's configuration as its default harness reads it.
func (w *World) boxConfig() *box.Config {
	return apply.ProviderConfig(w.e.FS, w.e.Getenv, w.p, w.seedModel, w.seedSmall)
}

// config: the configuration as the world's harness reads it (its models in Models; ForHarness).
func (w *World) config() *box.Config { return w.boxConfig().ForHarness(w.harness) }

// cat: the world's harness's model catalog.
func (w *World) cat() box.Catalog { return w.ab.CatalogOf(w.harness) }

func (w *World) deployed() (*box.Config, error) {
	if info, err := w.e.FS.Stat(w.p.ConfigDeployed); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("the box has no deployed configuration. Run sudo abox config sync")
	}
	data, err := w.e.FS.ReadFile(w.p.ConfigDeployed)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", w.p.ConfigDeployed, err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid JSON", w.p.ConfigDeployed)
	}
	return box.ConfigFrom(doc).ForHarness(w.harness), nil
}

func (w *World) keys() box.Keys { return box.Keys{Has: w.store.Has} }

func newWorld(ctx context.Context, e *flow.Env, p box.Paths) *World {
	w := &World{ctx: ctx, e: e, p: p}
	w.ab = apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())
	w.ab.ProbeProgram = e.ProbeProgram(p)
	w.store = w.ab.Store
	return w
}

// probe runs `abox probe ARGS` in a unit that can decrypt only that credential (its lines: the details of a quiet
// command); failing to run is a failure.
func (w *World) probe(name, file string, setenv []string, args ...string) bool {
	return w.ab.ProbeTo(sys.DetailsOf(w.e.Out), name, file, setenv, args...)
}

func (w *World) askError(err error, name string) error {
	quit := apply.AskError(err, name)
	if quit != nil && errors.Is(quit, sys.ErrInterrupted) {
		return flow.Exit(130)
	}
	return quit
}

func (w *World) newValue(name string, aliases []string) (secret.Secret, error) {
	v, err := w.ab.NewValue(w.src, name, aliases)
	if err != nil && errors.Is(err, sys.ErrInterrupted) {
		return secret.Secret{}, flow.Exit(130)
	}
	return v, err
}

// replace asks for provider id's new key (name), then probes it and puts it in place when it passes; a converted command
// shows the probe as a step, after the question.
func (w *World) replace(id, name, verb string, aliases []string, setenv []string, probe ...string) (bool, error) {
	if w.e.Progress == nil {
		ok, err := w.ab.Replace(w.src, name, verb, aliases, setenv, probe...)
		if err != nil && errors.Is(err, sys.ErrInterrupted) {
			return false, flow.Exit(130)
		}
		return ok, err
	}
	value, err := w.newValue(name, aliases)
	if err != nil {
		return false, err
	}
	staged, err := w.store.Stage(name, ".rotate", value)
	value.Destroy()
	if err != nil {
		return false, fmt.Errorf("could not seal the %s credential", name)
	}
	var ok bool
	w.e.Step("Testing "+id+"'s key", func() (bool, string) {
		ok, err = w.ab.CommitAfterProbe(name, staged, verb, setenv, probe...)
		if err != nil || !ok {
			return false, id + "'s key failed its test"
		}
		if w.untested(name) {
			return true, id + "'s key " + verb + ", not tested"
		}
		return true, id + "'s key works · " + verb
	})
	return ok, err
}

func (w *World) setUntested(name string, aliases []string) error {
	value, err := w.newValue(name, aliases)
	if err != nil {
		return err
	}
	staged, err := w.store.Stage(name, ".rotate", value)
	value.Destroy()
	if err != nil {
		return fmt.Errorf("could not seal the %s credential", name)
	}
	if err := w.store.Commit(name, staged); err != nil {
		return err
	}
	w.info("sealed %s (not tested)", name)
	return nil
}

func (w *World) unitInstalled(unit string) bool {
	info, err := w.e.FS.Stat(filepath.Join(w.p.Systemd, unit))
	return err == nil && !info.IsDir()
}

func (w *World) restart(unit string) bool {
	if !w.unitInstalled(unit) {
		return true
	}
	if err := sys.Systemctl(w.ctx, w.e.Runner, "enable", unit); err != nil {
		w.warn("%v. Run sudo abox doctor", err)
		return false
	}
	if sys.Systemctl(w.ctx, w.e.Runner, "restart", unit) == nil {
		w.restarted = append(w.restarted, unit)
		w.info("%s restarted", unit)
		return true
	}
	w.warn("could not restart %s. Run sudo abox doctor", unit)
	return false
}

func (w *World) waitForServer() bool {
	return w.ab.WaitForServer(-1)
}

func (w *World) applyConfig() bool {
	from, owed := len(w.restarted), len(w.deferred)
	ok := w.e.Step("Applying the configuration", func() (bool, string) {
		if !w.applyConfigOnce() {
			return false, apply.NotAppliedWords(nil, w.extFailed)
		}
		return true, "Applied · " + w.restartWords(w.restarted[from:], w.deferred[owed:])
	})
	w.applied = &ok
	return ok
}

// restartWords: what an apply restarted, the harness by its manifest's name, and what waits for the runs in flight.
func (w *World) restartWords(restarted, deferred []string) string {
	harness := apply.HarnessUnitAt(w.e.FS, w.p)
	name := func(unit string) string {
		if unit == harness {
			if m := apply.ActiveHarnessManifest(w.e.FS, w.p); m != nil && m.Name != "" {
				return m.Name
			}
			return "the harness"
		}
		return strings.TrimSuffix(strings.TrimPrefix(unit, "abox-"), ".service")
	}
	names := func(units []string) string {
		var out []string
		for _, u := range units {
			if n := name(u); !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		if len(out) > 1 {
			return strings.Join(out[:len(out)-1], ", ") + " and " + out[len(out)-1]
		}
		return strings.Join(out, "")
	}
	var parts []string
	if len(restarted) > 0 {
		parts = append(parts, names(restarted)+" restarted")
	}
	if len(deferred) > 0 {
		parts = append(parts, names(deferred)+" restarts when its runs finish")
	}
	if len(parts) == 0 {
		return "nothing to restart"
	}
	return strings.Join(parts, "; ")
}

func (w *World) applyConfigOnce() bool {
	a, err := w.e.Admin(w.ctx, w.p)
	if err == nil {
		if info, serr := w.e.FS.Stat(a.File); serr != nil || !info.Mode().IsRegular() {
			err = errors.New("missing")
		}
	}
	if err != nil {
		w.warn("could not find the admin configuration. Run sudo abox config sync")
		return false
	}
	// the steps need the service account, which the verbs' paths do not look up
	p, err := w.e.BoxPaths(w.ctx, true)
	if err == nil {
		w.applyPaths = &p
		b := w.ab.Clone()
		b.P = p
		if w.locked {
			err = engine.ApplyLocked(w.ctx, b, a.File)
		} else {
			err = engine.Apply(w.ctx, b, a.File, false)
		}
		w.restarted = append(w.restarted, b.Restarted...)
		w.deferred = append(w.deferred, b.Deferred...)
	}
	if err != nil && !errors.Is(err, apply.ErrSaid) {
		w.warn("%v", err)
	}
	// an extension's failure says its own way out; the core applied the configuration
	if w.extFailed = apply.FailedIDs(err); err != nil && w.extFailed == nil {
		w.warn("abox config sync failed. Fix the problem, then run sudo abox config sync")
	}
	if err != nil {
		return false
	}
	return true
}

func (w *World) CredName(id string) string { return w.keys().CredName(id) }

func (w *World) Testable(id string) bool {
	return w.probeArgs(nil, id, w.keys().CredName(id)) != nil
}

// untested: credential name's last probe passed without a test of the key (a public model list, no model chosen).
func (w *World) untested(name string) bool {
	r, ok := w.LastProbe(name)
	return ok && r.Verdict == box.ProbeUntestable
}

func (w *World) LastProbe(name string) (box.ProbeRecord, bool) { return w.ab.LastProbe(name) }

func (w *World) LookupModel(ref string) box.ModelInfo {
	return box.LookupModel(w.config(), w.cat(), ref)
}
