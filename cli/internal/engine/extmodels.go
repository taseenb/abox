package engine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
)

// The extensions' models on the engine's side: an install or update whose model does not resolve, or whose provider's
// key is not sealed, is refused; a service listing a model is rendered with it resolved; hooks are told the models.

// ModelRefusal says why m cannot be installed or updated on cfg: the first model that does not resolve or whose
// provider's key is not sealed; "" when each can run.
func ModelRefusal(b *apply.Box, m *ext.Manifest, cfg *box.Config, options map[string]any) string {
	if b == nil || m == nil || len(m.Models) == 0 {
		return ""
	}
	for _, u := range m.SelectModels(cfg, options, b.Cat, b.Keys()) {
		if reason := u.Refusal(b.Store.Has); reason != "" {
			return reason
		}
	}
	return ""
}

type extRefusal struct{ id, reason string }

// refused: the configuration's installs and updates (not drifts, which convergence answers) that a model or an old Docker
// refuses, in plan order, then the installed extensions whose newly chosen model their containers cannot reach.
func (e *Extensions) refused(desired ext.Desired, state ext.State) ([]extRefusal, error) {
	if e.B == nil {
		return nil, nil
	}
	changes, err := ext.Plan(e.Cat, desired, state, nil, nil, e.digest)
	if err != nil {
		return nil, err
	}
	var out []extRefusal
	harnesses := apply.HarnessesAt(e.S.FS, e.P)
	for _, c := range changes {
		if c.Action == ext.ActionRemove && slices.Contains(harnesses, c.ID) {
			if reason := HarnessHeld(e.Ctx, e.S.Runner, e.P, c.ID, c.ID == apply.HarnessAt(e.S.FS, e.P), "sync again"); reason != "" {
				out = append(out, extRefusal{c.ID, reason})
			}
			continue
		}
		m, reason := e.Cat[c.ID], ""
		switch c.Action {
		case ext.ActionInstall:
			reason = InstallRefusal(e.B, m, e.cfg, desired[c.ID])
		case ext.ActionUpdate:
			if reason = ModelRefusal(e.B, m, e.cfg, desired[c.ID]); reason == "" {
				reason = apply.OldDocker(e.Ctx, e.S.Runner, m)
			}
		}
		if reason != "" {
			out = append(out, extRefusal{c.ID, reason})
		}
	}
	for _, id := range sortedKeys(desired) {
		// also with no change planned: the choice may be the agents' small or default model
		if _, installed := state[id]; installed && !slices.ContainsFunc(out, func(r extRefusal) bool { return r.id == id }) {
			if reason := e.localModelChosen(e.Cat[id], desired[id]); reason != "" {
				out = append(out, extRefusal{id, reason})
			}
		}
	}
	return out, nil
}

// Refusals lists the configuration's extensions that cannot be installed or updated now (an unchanged installed one is
// not asked: the doctor warns).
func (e *Extensions) Refusals(cfg *box.Config) []string {
	desired, err := e.desiredFor(cfg)
	if err != nil {
		return nil // the configuration's own check said what is wrong
	}
	state, err := e.State()
	if err != nil {
		return []string{"ERROR: " + err.Error()}
	}
	refused, err := e.refused(desired, state)
	if err != nil {
		return nil // the plan says it
	}
	var lines []string
	for _, r := range refused {
		lines = append(lines, "ERROR: extensions."+r.id+": "+r.reason)
	}
	return lines
}

// CostNotice is what the installer says after adding m: an extension with a model spends on it, and abox does not count it.
func CostNotice(m *ext.Manifest) string {
	if m == nil || len(m.Models) == 0 {
		return ""
	}
	return box.ModelCostNotice(m.Name)
}

// modelError: a model a service lists cannot run; its units are not rendered.
type modelError struct{ reason string }

func (m *modelError) Error() string { return m.reason }

// config: the configuration being applied, else the deployed one.
func (e *Extensions) config() *box.Config {
	if e.cfg != nil {
		return e.cfg
	}
	return apply.ReadConfig(e.S.FS, e.P.ConfigDeployed)
}

// resolvedModels: m's resolving models by name; the error (*modelError) names the first needed one that does not.
func (e *Extensions) resolvedModels(m *ext.Manifest, options map[string]any, needed []string) (map[string]ext.ResolvedModel, error) {
	if len(m.Models) == 0 {
		return nil, nil
	}
	if e.B == nil {
		return nil, fmt.Errorf("extension %s: its models are resolved on the box's configuration, which this run has not read", m.ID)
	}
	out := map[string]ext.ResolvedModel{}
	for _, u := range m.SelectModels(e.config(), options, e.B.Cat, e.B.Keys()) {
		reason := u.Refusal(e.B.Store.Has)
		if reason != "" && slices.Contains(needed, u.Model) {
			return nil, &modelError{reason: reason}
		}
		if u.Choice.OK {
			out[u.Model] = u.Resolved()
		}
	}
	return out, nil
}

// modelsEnv: ABOX_EXT_MODELS for m's hooks (never a key).
func (e *Extensions) modelsEnv(m *ext.Manifest, options map[string]any) string {
	if len(m.Models) == 0 || e.B == nil {
		return ext.ModelsEnv(m, nil)
	}
	models, _ := e.resolvedModels(m, options, nil)
	return ext.ModelsEnv(m, models)
}

func isModelError(err error) bool {
	var m *modelError
	return errors.As(err, &m)
}
