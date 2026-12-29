package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
)

// The prompts as operations: planned in a private copy, applied under the prompt's lock and the apply lock. A
// request's name, stamp or text is never echoed. The writes are sensitive: a prompt steers the agents.

func init() {
	register(
		&Op{Name: "prompts.list", Root: true, Timeout: time.Minute, Decode: strict[NoArgs], Run: typed(promptsList)},
		&Op{Name: "prompts.read", Root: true, Timeout: time.Minute, AnswerMax: promptReadMax, Decode: strict[PromptArgs],
			Run: typed(promptsRead)},
		&Op{Name: "prompts.backups", Root: true, Timeout: time.Minute, Decode: strict[PromptArgs], Run: typed(promptsBackups)},
		&Op{Name: "prompts.write", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: counted[PromptWriteArgs], Run: typed(promptsWrite), AuditArgs: promptAudit},
		&Op{Name: "prompts.reset", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: counted[PromptStepArgs], Run: typed(promptsReset), AuditArgs: promptAudit},
		&Op{Name: "prompts.restore", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout,
			Decode: counted[PromptRestoreArgs], Run: typed(promptsRestore), AuditArgs: promptAudit},
		&Op{Name: "prompts.keep", Write: true, Root: true, Sensitive: true, Timeout: configTimeout,
			Decode: counted[PromptKeepArgs], Run: typed(promptsKeep), AuditArgs: promptAudit},
	)
}

// promptReadMax is the longest prompts.read answer, JSON-escaped.
const promptReadMax = 4 << 20

type PromptArgs struct {
	Name string `json:"name"`
}

type lineCounts struct {
	added, removed int
	set            bool
}

type PromptWriteArgs struct {
	Name   string  `json:"name"`
	Text   *string `json:"text"`
	Base   string  `json:"base"`
	Step   string  `json:"step"`
	Digest string  `json:"digest"`
	counts *lineCounts
}

type PromptStepArgs struct {
	Name   string `json:"name"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
	counts *lineCounts
}

type PromptRestoreArgs struct {
	Name   string `json:"name"`
	Stamp  string `json:"stamp"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
	counts *lineCounts
}

type PromptKeepArgs struct {
	Name   string `json:"name"`
	counts *lineCounts
}

type countedArgs interface {
	PromptWriteArgs | PromptStepArgs | PromptRestoreArgs | PromptKeepArgs
}

func counted[A countedArgs](raw json.RawMessage) (any, error) {
	v, err := strict[A](raw)
	if err != nil {
		return nil, err
	}
	n := &lineCounts{}
	switch a := v.(type) {
	case PromptWriteArgs:
		a.counts = n
		return a, nil
	case PromptStepArgs:
		a.counts = n
		return a, nil
	case PromptRestoreArgs:
		a.counts = n
		return a, nil
	case PromptKeepArgs:
		a.counts = n
		return a, nil
	}
	return v, nil
}

func promptAudit(args any) map[string]any {
	out := map[string]any{}
	var n *lineCounts
	switch a := args.(type) {
	case PromptWriteArgs:
		out["name"], out["step"], n = a.Name, a.Step, a.counts
	case PromptStepArgs:
		out["name"], out["step"], n = a.Name, a.Step, a.counts
	case PromptRestoreArgs:
		out["name"], out["step"], n = a.Name, a.Step, a.counts
		if validStamp(a.Stamp) {
			out["stamp"] = a.Stamp
		}
	case PromptKeepArgs:
		out["name"], n = a.Name, a.counts
	default:
		return nil
	}
	if name, _ := out["name"].(string); !isPrompt(name) {
		delete(out, "name")
	}
	if s, ok := out["step"]; ok && s != StepPlan && s != StepApply {
		delete(out, "step")
	}
	if n != nil && n.set {
		out["added"], out["removed"] = n.added, n.removed
	}
	return out
}

func isPrompt(name string) bool {
	_, ok := box.PromptByName(name)
	return ok
}

func prompts(ctx context.Context, d Deps) (*adminfiles.PromptsWhere, error) {
	w, err := adminfiles.LocatePrompts(ctx, d.env())
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return w, nil
}

// promptTexts refuses a name that is not one of the seven without its text.
func promptTexts(ctx context.Context, d Deps, name string) (*adminfiles.PromptsWhere, *adminfiles.Texts, error) {
	if !isPrompt(name) {
		names := make([]string, 0, len(box.Prompts))
		for _, p := range box.Prompts {
			names = append(names, p.Name)
		}
		return nil, nil, BadRequest("name is one of %s", strings.Join(names, ", "))
	}
	w, err := prompts(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	t, err := w.Texts(name)
	if err != nil {
		return nil, nil, Refused("%v", err)
	}
	return w, t, nil
}

func promptsList(ctx context.Context, d Deps, _ NoArgs) (*adminfiles.ListPrompts, error) {
	w, err := prompts(ctx, d)
	if err != nil {
		return nil, err
	}
	return w.List()
}

// PromptText: Yours is the admin's override, Base the default it was written from (nil: none).
type PromptText struct {
	Name         string              `json:"name"`
	Kind         string              `json:"kind"`
	Description  string              `json:"description"`
	State        string              `json:"state"`
	Yours        *string             `json:"yours,omitempty"`
	Base         *string             `json:"base,omitempty"`
	Default      string              `json:"default"`
	Digest       string              `json:"digest"`
	Placeholders []PromptPlaceholder `json:"placeholders"`
	FrontMatter  string              `json:"front_matter,omitempty"`
	Changed      []string            `json:"changed,omitempty"`
}

type PromptPlaceholder struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

func promptsRead(ctx context.Context, d Deps, a PromptArgs) (*PromptText, error) {
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	p := t.Prompt
	out := &PromptText{Name: p.Name, Kind: p.Kind, Description: p.Description, Default: string(t.Default),
		State: adminfiles.State(t.Override != nil, t.Base != nil, t.Base, t.Default), Digest: overrideDigest(t),
		Placeholders: []PromptPlaceholder{}}
	if t.Override != nil {
		s := string(t.Override)
		out.Yours = &s
	}
	if t.Base != nil {
		s := string(t.Base)
		out.Base = &s
	}
	for _, name := range p.Placeholders {
		required := false
		for _, r := range p.Required {
			required = required || r == name
		}
		out.Placeholders = append(out.Placeholders, PromptPlaceholder{Name: name, Required: required})
	}
	if p.Kind == box.PromptAgent {
		data, err := d.S.FS.ReadFileLimit(filepath.Join(w.Tree, filepath.FromSlash(p.Default)), box.PromptFileLimit)
		if err != nil {
			return nil, fmt.Errorf("cannot read abox's %s: %w", p.Name, err)
		}
		front, _, ok := box.SplitFrontMatter(data)
		if !ok {
			return nil, fmt.Errorf("abox's %s has no front matter", p.Name)
		}
		out.FrontMatter = string(front)
	}
	if out.State == box.PromptStateChanged {
		diff, err := w.Diff(p.Name, true)
		if err != nil {
			return nil, Refused("%v", err)
		}
		out.Changed = diff.Diff
	}
	return out, nil
}

func overrideDigest(t *adminfiles.Texts) string {
	if t.Override == nil {
		return ""
	}
	sum := sha256.Sum256(t.Override)
	return hex.EncodeToString(sum[:])
}

func promptsBackups(ctx context.Context, d Deps, a PromptArgs) (*adminfiles.BackupList, error) {
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	return w.BackupsOf(t.Prompt.Name)
}

func promptsWrite(ctx context.Context, d Deps, a PromptWriteArgs) (any, error) {
	if a.Text == nil {
		return nil, BadRequest("text is the prompt's whole text")
	}
	if len(*a.Text) > box.PromptFileLimit {
		return nil, BadRequest("text is larger than %d KiB", box.PromptFileLimit>>10)
	}
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	if overrideDigest(t) != a.Base {
		return nil, Conflict("%s changed since it was read. Read it again", t.Prompt.Name)
	}
	x, err := t.Edit([]byte(*a.Text))
	if err != nil {
		return nil, writeRefused(err)
	}
	return plannedPrompt(ctx, d, w, a.Step, a.Digest, x, a.counts)
}

func promptsReset(ctx context.Context, d Deps, a PromptStepArgs) (any, error) {
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	x, err := t.Reset()
	if err != nil {
		return nil, writeRefused(err)
	}
	return plannedPrompt(ctx, d, w, a.Step, a.Digest, x, a.counts)
}

func promptsRestore(ctx context.Context, d Deps, a PromptRestoreArgs) (any, error) {
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	if !validStamp(a.Stamp) {
		return nil, BadRequest("stamp is not a backup's stamp, like 20261119T213000.000Z. prompts.backups lists them")
	}
	x, err := w.Restore(t, a.Stamp)
	if err != nil {
		return nil, Refused("%v", err)
	}
	return plannedPrompt(ctx, d, w, a.Step, a.Digest, x, a.counts)
}

func promptsKeep(ctx context.Context, d Deps, a PromptKeepArgs) (any, error) {
	w, t, err := promptTexts(ctx, d, a.Name)
	if err != nil {
		return nil, err
	}
	x, err := t.Keep()
	if err != nil {
		return nil, writeRefused(err)
	}
	count(a.counts, x)
	p, err := w.Plan(ctx, x.Change)
	if err != nil {
		return nil, err
	}
	if !p.Plan.Valid {
		return nil, Refused("the configuration is not valid: %s", problemWords(p.Plan.Problems))
	}
	return applyPrompt(ctx, d, w, p.Digest, x)
}

func writeRefused(err error) error {
	return Refused("%v", err)
}

func count(n *lineCounts, x *adminfiles.Write) {
	if n != nil {
		n.added, n.removed = x.Counts()
		n.set = true
	}
}

func plannedPrompt(ctx context.Context, d Deps, w *adminfiles.PromptsWhere, step, digest string, x *adminfiles.Write, n *lineCounts) (any, error) {
	switch step {
	case StepPlan:
		if digest != "" {
			return nil, BadRequest("digest is for step apply only")
		}
		count(n, x)
		p, err := w.Plan(ctx, x.Change)
		if err != nil {
			return nil, err
		}
		return &Planned{Plan: p.Plan, Digest: p.Digest}, nil
	case StepApply:
		if digest == "" {
			return nil, BadRequest("step apply needs the digest of its plan")
		}
		count(n, x)
		return applyPrompt(ctx, d, w, digest, x)
	}
	return nil, BadRequest("step is plan or apply")
}

func applyPrompt(ctx context.Context, d Deps, w *adminfiles.PromptsWhere, digest string, x *adminfiles.Write) (*ConfigApplied, error) {
	via := ""
	if d.Actor.Via == ViaWeb {
		via = "web"
	}
	if d.Apply != nil {
		w.Run = d.Apply
	}
	res, err := w.Apply(ctx, x.Change, digest, adminfiles.Holder{User: w.Admin.User, Via: via})
	var busy *adminfiles.BusyError
	var locked *adminfiles.PromptBusyError
	var stale *adminfiles.StaleError
	var invalid *adminfiles.InvalidError
	switch {
	case err == nil:
		return &ConfigApplied{Plan: res.Plan, Applied: true, Restarted: res.Restarted, Reloaded: res.Reloaded, DeployedBackup: res.DeployedBackup}, nil
	case errors.As(err, &busy):
		return nil, Conflict("%s", busy.Words)
	case errors.As(err, &locked):
		return nil, Conflict("%v", locked.Err)
	case errors.As(err, &stale):
		return nil, stalePlan(stale.Planned.Plan, stale.Planned.Digest)
	case errors.As(err, &invalid):
		return nil, Refused("the configuration is not valid: %s", problemWords(invalid.Plan.Problems))
	case errors.Is(err, apply.ErrStale):
		return nil, Conflict("%v", err)
	case res == nil:
		return nil, err
	}
	return nil, &Error{Kind: KindFailed, Detail: applyWords(err), Err: err}
}
