package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The extension operations: catalog, health, add and remove (planned first), and purge in two steps (the id typed
// again). The list and status read what the caller may.

func init() {
	register(
		&Op{Name: "ext.list", Timeout: time.Minute, AnswerMax: extListMax, Decode: strict[NoArgs], Run: typed(extList)},
		&Op{Name: "ext.status", Timeout: 2 * time.Minute, Decode: strict[ExtIDArgs], Run: typed(extStatus)},
		&Op{Name: "ext.add", Write: true, Root: true, Sensitive: true, Plan: true, Proposed: true, Timeout: configTimeout, Decode: strict[ExtAddArgs],
			Run: typed(extAdd), AuditArgs: extAudit},
		&Op{Name: "ext.update", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout, Decode: strict[ExtUpdateArgs],
			Run: typed(extUpdate), AuditArgs: extAudit},
		&Op{Name: "ext.stage", Write: true, Root: true, Sensitive: true, Plan: true, Timeout: configTimeout, Decode: strict[ExtStageArgs],
			Run: typed(extStage), AuditArgs: extAudit},
		&Op{Name: "ext.remove", Write: true, Root: true, Plan: true, Timeout: configTimeout, Decode: strict[ExtRemoveArgs],
			Run: typed(extRemove), AuditArgs: extAudit},
		&Op{Name: "ext.purge", Write: true, Root: true, Sensitive: true, Timeout: configTimeout, Decode: strict[ExtPurgeArgs],
			Run: typed(extPurge), AuditArgs: extAudit},
	)
}

type ExtIDArgs struct {
	ID string `json:"id"`
}

func extEnv(ctx context.Context, d Deps) (extflow.Env, error) {
	e := d.env()
	env, err := extflow.NewEnv(ctx, e.Session, e.IsRoot == nil || e.IsRoot())
	if err != nil {
		return extflow.Env{}, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return env, nil
}

func extView(ctx context.Context, d Deps) (*extflow.View, extflow.Env, error) {
	env, err := extEnv(ctx, d)
	if err != nil {
		return nil, env, err
	}
	v, err := extflow.Load(ctx, env)
	if err != nil {
		return nil, env, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	return v, env, nil
}

func extKnown(v *extflow.View, verb, id string) (*ext.Manifest, error) {
	m, err := v.Known(verb, id)
	return m, repoError(err)
}

type ExtList struct {
	File       string     `json:"file"`
	Extensions []ExtEntry `json:"extensions"`
	// SourceNeedsRoot: an outside extension's source is root's to read (the CLI's hint).
	SourceNeedsRoot bool `json:"-"`
}

type ExtEntry struct {
	extflow.Entry
	Options map[string]ext.Option `json:"options"`
	Config  json.RawMessage       `json:"config,omitempty"`
	// Icon: its icon as a data URL (extIcon); none: absent.
	Icon string `json:"icon,omitempty"`
	// Ops: an installed extension's ops a person may run (the web's form; its callbacks left out); none: absent.
	Ops []ExtEntryOp `json:"ops,omitempty"`
}

// ExtEntryOp is one op as `abox ext ops` shows it, for a form: its catalog name (ID.NAME), its summary, whether it writes
// (the web server's word), needs a fresh login or begins a browser hand-off, and each arg's declaration.
type ExtEntryOp struct {
	Name      string               `json:"name"`
	Summary   string               `json:"summary"`
	Write     bool                 `json:"write"`
	Sensitive bool                 `json:"sensitive"`
	Handoff   bool                 `json:"handoff"`
	Args      map[string]ext.OpArg `json:"args"`
}

// extOps: m's ops as the web server allows them (ext.OpCatalog's rows), less the callbacks only its own route asks.
func extOps(m *ext.Manifest) []ExtEntryOp {
	var out []ExtEntryOp
	for _, name := range m.OpNames() {
		o := m.Ops[name]
		if o.Callback {
			continue
		}
		args := o.Args
		if args == nil {
			args = map[string]ext.OpArg{}
		}
		out = append(out, ExtEntryOp{Name: ext.OpName(m.ID, name), Summary: o.Summary, Write: o.Audited(), Sensitive: o.Sensitive,
			Handoff: o.Handoff != nil, Args: args})
	}
	return out
}

func extList(ctx context.Context, d Deps, _ NoArgs) (*ExtList, error) {
	v, _, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	cfg := box.EditConfig(nil)
	if data, err := d.S.FS.ReadFile(v.File); err == nil {
		if doc, err := box.ParseDoc(data); err == nil {
			cfg = box.EditConfig(doc)
		}
	}
	list := v.List()
	out := &ExtList{File: v.File, Extensions: []ExtEntry{}, SourceNeedsRoot: list.SourceNeedsRoot}
	for _, x := range list.Extensions {
		entry := ExtEntry{Entry: x}
		if m := v.Cat[x.ID]; m != nil { // a broken outside entry has no manifest of the catalog
			entry.Options, entry.Icon = m.Options, extIcon(d, m)
			if v.State[x.ID].Settled() { // the ops the web server allows (engine's writeOps: the catalog's, when settled)
				entry.Ops = extOps(m)
			}
		}
		if entry.Options == nil {
			entry.Options = map[string]ext.Option{}
		}
		if opts, there := cfg.ExtensionEntry(x.ID); there {
			entry.Config = json.RawMessage(bytes.TrimSpace(box.FormatCompact(opts)))
		}
		out.Extensions = append(out.Extensions, entry)
	}
	return out, nil
}

func extStatus(ctx context.Context, d Deps, args ExtIDArgs) (*extflow.Status, error) {
	v, env, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	var ids []string
	if args.ID != "" {
		if _, err := extKnown(v, "status", args.ID); err != nil {
			return nil, err
		}
		ids = []string{args.ID}
	}
	return v.Statuses(ctx, env, ids), nil
}

type ExtAddArgs struct {
	ID      string          `json:"id"`
	Options json.RawMessage `json:"options"`
	Step    string          `json:"step"`
	Digest  string          `json:"digest"`
	// AllowRootEquivalent: an outside tree added again is a consent too: a root-equivalent one needs it.
	AllowRootEquivalent bool `json:"allow_root_equivalent"`
	// Model: a harness's default model (its extensions.<id>.models.default), set with the add; none: as the options say.
	Model string `json:"model,omitempty"`
	// Set: the CLI's --set KEY=VALUE, in process only; Unset: ext set's --unset KEY, after Set.
	Set   []string `json:"-"`
	Unset []string `json:"-"`
}

func extensionsOf(doc any, file string) (*box.Object, error) {
	cfg := box.EditConfig(doc)
	if !cfg.IsObject() {
		return nil, Refused("%s is not a JSON object", file)
	}
	exts, ok := cfg.Extensions()
	if !ok {
		return nil, Refused("%s: the extensions key is not an object", file)
	}
	return exts, nil
}

// optionsArg decodes an operation's options (ext.add, ext.stage): a JSON object of the manifest's option values, or
// nil when none is given.
func optionsArg(raw json.RawMessage) (*box.Object, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	doc, err := box.ParseDoc([]byte(trimmed))
	obj, isObj := doc.(*box.Object)
	if err != nil || !isObj {
		return nil, BadRequest("options is an object")
	}
	return obj, nil
}

func extAdd(ctx context.Context, d Deps, args ExtAddArgs) (any, error) {
	v, env, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	m, err := extKnown(v, "add", args.ID)
	if err != nil {
		return nil, err
	}
	// an answer's proposal never adds a root-equivalent extension, whatever its origin: refused at its plan,
	// so neither client offers an Apply
	if d.Actor.Ask && m.Risk(v.Contracts()).Level == ext.RiskRoot {
		return nil, Refused("%s is root-equivalent, so abox does not add it from an answer. Run abox ext add %s yourself "+
			"to read what it may do", args.ID, args.ID)
	}
	obj, err := optionsArg(args.Options)
	if err != nil {
		return nil, err
	}
	var opts any
	if obj != nil {
		opts = obj
	}
	if opts != nil && len(args.Set)+len(args.Unset) > 0 {
		return nil, BadRequest("options or set, not both")
	}
	if err := addModelArg(args.ID, args.Model); err != nil {
		return nil, err
	}
	if v.File == "" {
		return nil, &Error{Kind: KindFailed, Detail: "cannot determine the admin account"}
	}
	readd := m.Origin == ext.OriginOutside && m.Source != nil && !v.Config[args.ID]
	if readd && args.Step == StepApply && m.Risk(v.Contracts()).Level == ext.RiskRoot && !args.AllowRootEquivalent {
		return nil, rootRefused(args.ID)
	}
	res, err := planned(ctx, d, args.Step, args.Digest, docEdit(v.File, func(doc any) error {
		exts, err := extensionsOf(doc, v.File)
		if err != nil {
			return err
		}
		// the harness there stays the default when the file names none yet: settled before the add, then after it
		box.EditConfig(doc).SettleHarness()
		switch {
		case opts != nil:
			exts.Set(args.ID, opts)
		case len(args.Set)+len(args.Unset) > 0:
			entry := box.NewObject()
			if old, there := exts.Get(args.ID); there {
				o, ok := old.(*box.Object)
				if !ok {
					return Refused("%s: extensions.%s is not an object", v.File, args.ID)
				}
				entry = o
			}
			if err := extflow.SetOptions(m, entry, args.Set); err != nil {
				return err
			}
			for _, key := range args.Unset {
				if err := ext.UnsetOption(m, entry, key); err != nil {
					return BadRequest("--unset %s: %v", key, err)
				}
			}
			exts.Set(args.ID, entry)
		default:
			if _, there := exts.Get(args.ID); !there {
				exts.Set(args.ID, box.NewObject())
			}
		}
		if args.Model != "" && !box.EditConfig(doc).SetHarnessModel(args.ID, args.Model) {
			return Refused("%s: extensions.%s is not an object", v.File, args.ID)
		}
		extflow.RequireIn(exts, v.Cat, args.ID)
		box.EditConfig(doc).SettleHarness() // a first harness is the default
		// a single contract (repo-host@1, memory@1) has one provider on a box
		if problems := ext.SingleProblems(v.Cat, exts.Keys(), v.Contracts()); len(problems) > 0 {
			return Refused("%s", strings.Join(problems, "; "))
		}
		return nil
	}))
	modelWarnings(ctx, d, res, err, args, v.Config[args.ID])
	// an outside extension dropped from the file (tree kept) shows its consent again, read-only
	if p, ok := res.(*Planned); ok && err == nil && readd {
		files, ferr := extflow.TreeFiles(env.S.FS, m)
		if ferr != nil {
			return nil, &Error{Kind: KindFailed, Detail: ferr.Error(), Err: ferr}
		}
		s := m.Source
		p.Consent = extflow.ConsentOf(m, files, extflow.ConsentSource{Kind: s.Kind, Location: s.Location, Ref: s.Ref, Commit: s.Commit},
			s.Digest, nil, v.Contracts())
		p.Consent.Staged = "" // nothing is staged: the tree is the catalog's
		p.Consent.Warnings = extflow.HostWarnings(env.S.FS, v.P, m)
	}
	// the next step after an add: the extension's own setup while it is not connected yet
	if a, ok := res.(*ConfigApplied); ok && err == nil && a.Applied {
		a.NotConnected = engine.NotConnected(d.S.FS, d.P, apply.ProviderConfig(d.S.FS, d.S.Getenv, d.P, nil, nil), args.ID)
	}
	return res, err
}

type ExtRemoveArgs struct {
	ID     string `json:"id"`
	Step   string `json:"step"`
	Digest string `json:"digest"`
}

func extRemove(ctx context.Context, d Deps, args ExtRemoveArgs) (any, error) {
	v, env, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	// a tree nothing holds is deleted after the apply
	tree := v.OutsideTree(args.ID)
	if tree == "" || v.Holds(args.ID) {
		if _, err := extKnown(v, "remove", args.ID); err != nil {
			return nil, err
		}
		if _, installed := v.State[args.ID]; !installed && !v.Config[args.ID] {
			return nil, Refused("%s is not installed", args.ID)
		}
	}
	if v.File == "" {
		return nil, &Error{Kind: KindFailed, Detail: "cannot determine the admin account"}
	}
	if box.IsHarness(args.ID) && v.Config[args.ID] {
		if err := harnessRemovable(ctx, d, v, args.ID); err != nil {
			return nil, err
		}
	}
	res, err := planned(ctx, d, args.Step, args.Digest, docEdit(v.File, func(doc any) error {
		exts, err := extensionsOf(doc, v.File)
		if err != nil {
			return err
		}
		if _, there := exts.Get(args.ID); !there {
			return nil
		}
		var deps []string
		for _, other := range exts.Keys() {
			if m := v.Cat[other]; m != nil && other != args.ID && slices.Contains(m.Requires, args.ID) {
				deps = append(deps, other)
			}
		}
		if len(deps) > 0 {
			sort.Strings(deps)
			return Refused("%s is required by %s. Remove that extension first", args.ID, strings.Join(deps, ", "))
		}
		box.EditConfig(doc).DropExtension(args.ID)
		return nil
	}))
	if p, ok := res.(*Planned); ok && err == nil && tree != "" {
		p.Deletes = []string{tree}
	}
	if applied, ok := res.(*ConfigApplied); ok && err == nil && applied.Applied && tree != "" {
		dir, derr := extflow.DropTree(ctx, env, args.ID)
		if derr != nil {
			return res, &Error{Kind: KindFailed, Detail: derr.Error(), Err: derr}
		}
		if dir != "" {
			applied.Deleted = []string{dir}
		}
	}
	return res, err
}

// ExtPurgeArgs: without Confirm the purge only says what it would delete (Targets).
type ExtPurgeArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm"`
}

// purgeLocked runs once ext.purge holds the apply lock (a test seam).
var purgeLocked = func() {}

func extPurge(ctx context.Context, d Deps, args ExtPurgeArgs) (*extflow.Changed, error) {
	v, e, err := extView(ctx, d)
	if err != nil {
		return nil, err
	}
	if _, err := extKnown(v, "purge", args.ID); err != nil {
		return nil, err
	}
	if args.Confirm != "" && args.Confirm != args.ID {
		return nil, BadRequest("confirm is the extension's id")
	}
	if v.Holds(args.ID) {
		return nil, Refused("%s is installed or in the configuration. Remove it first", args.ID)
	}
	eng, err := extflow.Engine(ctx, e, v)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	paths, images, creds, err := eng.PurgeTargets(args.ID)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	targets := append([]string{}, paths...)
	for _, image := range images {
		targets = append(targets, "image "+image)
	}
	targets = append(targets, creds...)
	res := &extflow.Changed{ID: args.ID, Action: "purged"}
	if args.Confirm == "" {
		res.Targets = targets
		return res, nil
	}
	// a remnant whose data are gone already deletes nothing, but still goes (else it stays listed as kept)
	if _, kept := v.Kept[args.ID]; len(targets) == 0 && !kept {
		res.Applied = true
		return dropTree(ctx, e, res)
	}
	lock, err := sys.AcquireApplyLock(ctx, v.P.Etc, e.S.Getenv, engine.ApplyLockWait)
	if err != nil {
		return nil, Conflict("%v", err)
	}
	defer lock.Release()
	purgeLocked()
	if held, err := extflow.StillGone(ctx, e, args.ID); err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	} else if held {
		return nil, Refused("%s was installed or added to the configuration again, so nothing was deleted", args.ID)
	}
	if err := eng.Remove(args.ID, true); err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	res.Applied, res.Deleted = true, targets
	lock.Release()
	return dropTree(ctx, e, res)
}

// dropTree: a purge deletes the outside tree nothing holds too.
func dropTree(ctx context.Context, e extflow.Env, res *extflow.Changed) (*extflow.Changed, error) {
	dir, err := extflow.DropTree(ctx, e, res.ID)
	if err != nil {
		return nil, &Error{Kind: KindFailed, Detail: err.Error(), Err: err}
	}
	if dir != "" {
		res.Deleted = append(res.Deleted, dir)
	}
	return res, nil
}

func extAudit(args any) map[string]any {
	out := map[string]any{}
	switch a := args.(type) {
	case ExtAddArgs:
		out["id"], out["step"] = a.ID, a.Step
		if box.ValidModelRef(a.Model) {
			out["model"] = a.Model
		}
		if doc, err := box.ParseDoc(a.Options); err == nil {
			if o, ok := doc.(*box.Object); ok {
				var keys []string
				for _, k := range o.Keys() {
					if validExtID(strings.ToLower(strings.ReplaceAll(k, "_", "-"))) {
						keys = append(keys, k)
					}
				}
				sort.Strings(keys)
				out["options"] = strings.Join(keys, ",")
			}
		}
	case ExtUpdateArgs:
		out["id"], out["step"] = a.ID, a.Step
		if ref, ok := updateAuditRef(a.Ref); ok {
			out["ref"] = ref
		}
	case ExtStageArgs:
		out = stageAudit(a)
	case ExtRemoveArgs:
		out["id"], out["step"] = a.ID, a.Step
	case ExtPurgeArgs:
		out["id"], out["confirmed"] = a.ID, a.Confirm != "" && a.Confirm == a.ID
	default:
		return nil
	}
	if id, _ := out["id"].(string); !validExtID(id) {
		delete(out, "id")
	}
	if s, ok := out["step"]; ok && s != StepPlan && s != StepApply {
		delete(out, "step")
	}
	return out
}

// validExtID: an audit line names no other string a request carried.
func validExtID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}
