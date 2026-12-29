package extflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/hostpkg"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The extensions as the box has them: catalog, state record, units and health.

const healthWait = 10 * time.Second

// healthDial reaches a provider's endpoint for health.provides; nil: the system's (tests point it at a fake).
var healthDial func(ctx context.Context, network, addr string) (net.Conn, error)

type View struct {
	P       box.Paths
	Src     string
	Cat     ext.Catalog
	State   ext.State
	Kept    ext.State
	Summary engine.Summary
	File    string
	Config  map[string]bool
	// Options: each configured extension's resolved options (filling a URL provider's endpoint).
	Options ext.Desired
	fs      ext.Reader
}

func Load(ctx context.Context, e Env) (*View, error) {
	p := e.P
	v := &View{P: p, Src: apply.SourceTree(e.S.Getenv, p), State: ext.State{}, Kept: ext.State{}, fs: e.S.FS}
	cat, problems := apply.Catalog(e.S.FS, v.Src, p)
	if problems != nil {
		return nil, fmt.Errorf("the extension catalog has problems: %s", strings.Join(problems, "; "))
	}
	v.Cat = cat
	if data, err := e.S.FS.ReadFile(p.Instance); err == nil {
		in, err := box.ReadInstance(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Instance, err)
		}
		if v.State, err = ext.StateOf(in); err != nil {
			return nil, err
		}
		if v.Kept, err = ext.KeptOf(in); err != nil {
			return nil, err
		}
	}
	if data, err := e.S.FS.ReadFile(filepath.Join(p.Etc, engine.SummaryFile)); err == nil {
		_ = json.Unmarshal(data, &v.Summary)
	}
	if a, err := e.admin(ctx); err == nil {
		v.File = a.File
		if data, err := e.S.FS.ReadFile(a.File); err == nil {
			if doc, err := box.ParseDoc(data); err == nil {
				cfg := box.ConfigFrom(doc)
				v.Options, _ = ext.DesiredOf(cat, cfg)
				v.Config = map[string]bool{}
				for _, x := range cfg.Extensions {
					v.Config[x.ID] = true
				}
			}
		}
	}
	return v, nil
}

func (v *View) Holds(id string) bool {
	_, installed := v.State[id]
	return installed || v.Config[id]
}

// StillGone: an apply since the caller's check may have installed or renamed id. held: delete nothing.
func StillGone(ctx context.Context, e Env, id string) (held bool, err error) {
	v, err := Load(ctx, e)
	if err != nil {
		return false, err
	}
	return v.Holds(id), nil
}

// Known is id's manifest, or the usage error listing the catalog. One the catalog lost is still removed and purged from
// its record's manifest, and its status is read from its record (a removed outside remnant: tree gone, data and
// credential kept; a record with no manifest is named by id and version).
func (v *View) Known(verb, id string) (*ext.Manifest, error) {
	if m := v.Cat[id]; m != nil {
		return m, nil
	}
	if verb == "remove" || verb == "purge" || verb == "status" {
		for _, s := range []ext.State{v.State, v.Kept} {
			if inst, ok := s[id]; ok {
				if m, err := inst.RecordedManifest(); err == nil {
					return m, nil
				}
				if verb == "status" {
					return &ext.Manifest{ID: id, Version: inst.Version}, nil
				}
			}
		}
	}
	if err := v.KeptOut(id); err != nil {
		return nil, fmt.Errorf("ext %s: %w", verb, err)
	}
	return nil, usagef("ext %s: there is no extension %s. The catalog has %s", verb, id, strings.Join(v.Cat.IDs(), ", "))
}

func (v *View) KeepsNothing(id string) bool {
	if !ext.IsID(id) || v.Cat[id] != nil || v.KeptOut(id) != nil {
		return false
	}
	_, installed := v.State[id]
	_, kept := v.Kept[id]
	return !installed && !kept && !v.Config[id]
}

// KeptOut says why the outside catalog's entry id does not join the catalog; nil when none.
func (v *View) KeptOut(id string) error {
	if v.fs == nil {
		return nil
	}
	for _, o := range apply.Outside(v.fs, v.Src, v.P) {
		if o.ID == id && o.Problems != nil {
			return fmt.Errorf("%s is in the outside catalog but does not load: %s", id, strings.Join(o.Problems, "; "))
		}
	}
	return nil
}

func (v *View) keptOutEntry(id string) *ext.OutsideEntry {
	if v.fs == nil || v.Cat[id] != nil {
		return nil
	}
	for _, o := range apply.Outside(v.fs, v.Src, v.P) {
		if o.ID == id && o.Problems != nil {
			return &o
		}
	}
	return nil
}

func (v *View) Repairs(id string) bool { return v.keptOutEntry(id) != nil }

func (v *View) repaired(id string) *ext.Manifest {
	o := v.keptOutEntry(id)
	if o == nil {
		return nil
	}
	m := &ext.Manifest{ID: id}
	if inst, ok := v.State[id]; ok {
		m.Version = inst.Version
		if rm, err := inst.RecordedManifest(); err == nil {
			m = rm
		}
	} else if o.Manifest != nil {
		cp := *o.Manifest
		m = &cp
	}
	m.Origin, m.Source = ext.OriginOutside, o.Source
	return m
}

func (v *View) dropped(id string) string {
	if v.Cat[id] == nil {
		return fmt.Sprintf("%s does not load and is not in the configuration. Run %sext remove %s to delete its tree", id, render.BoxHint, id)
	}
	return fmt.Sprintf("%s is not in the configuration, but its tree is kept. Run %sext add %s to add it again", id, render.BoxHint, id)
}

type Entry struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Version     string       `json:"version"` // the catalog's
	Requires    []string     `json:"requires,omitempty"`
	Provides    []string     `json:"provides,omitempty"` // the contracts its manifest provides, sorted
	Installed   string       `json:"installed,omitempty"`
	Status      string       `json:"status,omitempty"`
	Configured  *bool        `json:"configured"`
	Origin      string       `json:"origin"`
	Source      *EntrySource `json:"source,omitempty"`
	Latest      string       `json:"latest,omitempty"` // the newer version `ext update --check` recorded
	Data        bool         `json:"data,omitempty"`   // its manifest has a data.backup or data.restore hook
	Problem     string       `json:"problem,omitempty"`
	// Risk: its manifest's level (none: a manifest that does not load).
	Risk *ext.Risk `json:"risk,omitempty"`
}

// RiskWord is the level, "-" when it is not known.
func (x Entry) RiskWord() string {
	if x.Risk == nil {
		return "-"
	}
	return x.Risk.Level
}

type EntrySource struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Ref      string `json:"ref,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Path     string `json:"path,omitempty"`
	Digest   string `json:"digest"`
	AddedAt  string `json:"added_at"`
	Via      string `json:"via,omitempty"`
}

const StatusBroken = "broken"

// State: broken, installed, failed, added (not applied yet), removing (no longer configured) or available.
func (x Entry) State() string {
	in := x.Configured == nil || *x.Configured
	switch {
	case x.Status == StatusBroken:
		return StatusBroken
	case x.Status == ext.StatusFailed:
		return "failed"
	case x.Installed != "" && !in:
		return "removing"
	case x.Installed != "":
		return "installed"
	case x.Configured != nil && *x.Configured:
		return "added"
	}
	return "available"
}

type Unit struct {
	Name  string `json:"name"`
	User  bool   `json:"user,omitempty"` // the agents' user manager's
	State string `json:"state"`
	Idle  bool   `json:"idle,omitempty"` // a harness's service at rest, inactive while its socket listens (apply.IdleWords)
}

type Health struct {
	Check  string `json:"check"` // the URL, or the command
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	Idle   bool   `json:"idle,omitempty"` // not asked: its provider rests (apply.IdleWords)
}

type ExtStatus struct {
	ID        string `json:"id"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	// Status: installed, failed, or removed (a remnant keeps what a purge deletes).
	Status string  `json:"status,omitempty"`
	Units  []Unit  `json:"units,omitempty"`
	Health *Health `json:"health,omitempty"`
	// Kept: what a removed extension keeps for a purge (KeptBy).
	Kept []Effect `json:"kept,omitempty"`
	// Left: what stays on the box by decision (LeftOf).
	Left []Effect `json:"left,omitempty"`
	// Risk: the level and reasons (none: no readable manifest).
	Risk *ext.Risk `json:"risk,omitempty"`
	// Provides: each contract it provides and its socket (Provided).
	Provides []StatusProvide `json:"provides,omitempty"`
	// OK: installed, each unit healthy and its health check answered.
	OK bool `json:"ok"`
	// Previous: the tree the last update replaced, kept for `ext update ID --back` (KeptPrev).
	Previous *Prev `json:"previous,omitempty"`
}

// StatusProvide: a provided contract and its socket (/run/abox-svc/NAME/ID.sock) or URL.
type StatusProvide struct {
	Contract string `json:"contract"`
	Socket   string `json:"socket,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Effect: a journal entry's kind (ext.Kind*) and key, as the views show it.
type Effect struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
}

// KeptBy: what `ext purge` deletes of a removed extension: data folders, images, then credentials kept with data.
func KeptBy(inst ext.Installed) []Effect {
	dirs, images, creds := inst.Purges()
	dirs = ext.Outermost(dirs)
	var out []Effect
	for _, l := range []struct {
		kind string
		keys []string
	}{{ext.KindDataDir, dirs}, {ext.KindImage, images}, {ext.KindCredential, creds}} {
		for _, k := range l.keys {
			out = append(out, Effect{Kind: l.kind, Key: k})
		}
	}
	return out
}

// LeftOf: what neither removal nor purge takes off the box, the journal's never entries in order: the agents' folders,
// their subordinate ids, an outside namespace's folders; a folder a purge deletes as data (Docker's
// ~/.local/share/docker) aside.
func LeftOf(inst ext.Installed) []Effect {
	var out []Effect
	for _, e := range inst.Journal {
		if e.Undo != ext.UndoNever || inst.Journal.Has(ext.KindDataDir, e.Key) {
			continue
		}
		out = append(out, Effect{Kind: e.Kind, Key: e.Key})
	}
	return out
}

// EffectWords: the effects as ext status says them, comma separated.
func EffectWords(effects []Effect) string {
	words := make([]string, 0, len(effects))
	for _, x := range effects {
		w := render.Line(x.Key)
		switch x.Kind {
		case ext.KindDataDir:
			w = "data " + w
		case ext.KindImage:
			w = "image " + w
		case ext.KindCredential:
			w = "credential " + w
		case ext.KindSubids:
			w = "the subordinate ids of " + w
		}
		words = append(words, w)
	}
	return strings.Join(words, ", ")
}

type Status struct {
	Extensions []ExtStatus `json:"extensions"`
	OK         bool        `json:"ok"`
	// One: one extension asked by its id, which draws its risk level too.
	One bool `json:"-"`
}

func (s *Status) Human(w io.Writer, _ *render.Renderer) {
	if len(s.Extensions) == 0 {
		fmt.Fprintln(w, "no extension is installed. Run "+render.BoxHint+"ext list to see the catalog")
		return
	}
	for _, x := range s.Extensions {
		switch {
		case !x.Installed && x.Status == ext.StatusRemoved:
			name := x.ID
			if x.Version != "" {
				name += " " + render.Line(x.Version)
			}
			fmt.Fprintf(w, "%s: removed. Run sudo abox ext purge %s to delete what it keeps\n", name, x.ID)
			if s.One {
				drawStatusRisk(w, x.Risk)
			}
			drawJournal(w, x, "a purge leaves them")
			continue
		case !x.Installed:
			fmt.Fprintf(w, "%s: not installed. Run sudo abox ext add %s to add it\n", x.ID, x.ID)
			if s.One {
				drawStatusRisk(w, x.Risk)
			}
			continue
		case x.Status == ext.StatusFailed:
			fmt.Fprintf(w, "%s %s: failed. Run sudo abox config sync to try again\n", x.ID, x.Version)
		default:
			fmt.Fprintf(w, "%s %s: installed\n", x.ID, x.Version)
		}
		if s.One {
			drawStatusRisk(w, x.Risk)
		}
		for _, u := range x.Units {
			kind := "unit"
			if u.User {
				kind = "the agents' unit"
			}
			fmt.Fprintf(w, "  %s %s: %s\n", kind, u.Name, u.Words())
		}
		if h := x.Health; h != nil {
			word := "ok"
			if !h.OK {
				word = "FAILED"
			}
			if h.Detail != "" {
				word += " (" + h.Detail + ")"
			}
			fmt.Fprintf(w, "  health %s: %s\n", h.Check, word)
		}
		for _, p := range x.Provides {
			fmt.Fprintf(w, "  provides %s on %s\n", render.Line(p.Contract), render.Line(p.Socket+p.URL))
		}
		if p := x.Previous; p != nil {
			fmt.Fprintf(w, "  previous tree kept: %s, from before the update of %s. Run sudo abox ext update %s --back to go back to it\n", render.Line(p.Version), p.Date(), x.ID)
		}
		drawJournal(w, x, "a removal leaves them")
	}
}

// drawJournal: what x keeps for a purge, then what stays by decision.
func drawJournal(w io.Writer, x ExtStatus, left string) {
	if len(x.Kept) > 0 {
		fmt.Fprintf(w, "  kept: %s\n", EffectWords(x.Kept))
	}
	if len(x.Left) > 0 {
		fmt.Fprintf(w, "  left on the box: %s (%s)\n", EffectWords(x.Left), left)
	}
}

// drawStatusRisk: the level, then a line per reason (one below the level with its own).
func drawStatusRisk(w io.Writer, r *ext.Risk) {
	if r == nil {
		return
	}
	fmt.Fprintf(w, "  risk %s\n", render.Line(r.Level))
	for _, reason := range r.Reasons {
		text := render.Line(reason.Text)
		if reason.Level != r.Level {
			text += " (" + render.Line(reason.Level) + ")"
		}
		continued(w, 4, text)
	}
}

func (v *View) StatusOf(ctx context.Context, e Env, b *apply.Box, id string, root bool) ExtStatus {
	inst, ok := v.State[id]
	x := ExtStatus{ID: id, Installed: ok, Risk: v.riskOf(v.Cat[id])}
	if !ok {
		inst, ok = v.Kept[id]
	}
	if !ok {
		return x
	}
	if x.Risk == nil {
		if m, err := inst.RecordedManifest(); err == nil {
			x.Risk = v.riskOf(m)
		}
	}
	x.Version, x.Status, x.Left = inst.Version, inst.Status, LeftOf(inst)
	if !x.Installed {
		x.Status, x.Kept = ext.StatusRemoved, KeptBy(inst)
		return x
	}
	x.OK = inst.Settled()
	judge := func(ok bool) { x.OK = x.OK && ok }
	idle := map[string]bool{}
	for _, u := range inst.All().Units {
		unit := unitOf(ctx, b, u)
		x.Units, idle[u] = append(x.Units, unit), unit.Idle
		judge(unit.State == "active" || unit.Idle)
	}
	for _, u := range inst.All().UserUnits {
		st := "unknown. Run sudo abox ext status to see it"
		if root {
			res, err := b.AsAgents(nil, nil, "systemctl", "--user", "is-active", u)
			st = "unknown"
			if err == nil {
				if word := strings.TrimSpace(strings.SplitN(string(res.Stdout), "\n", 2)[0]); word != "" {
					st = word
				}
			}
			judge(st == "active")
		}
		x.Units = append(x.Units, Unit{Name: u, User: true, State: st})
	}
	if m := v.Cat[id]; m != nil {
		if len(m.Provides) > 0 {
			x.Health = v.health(ctx, e.S.Web(), m, v.optionsOf(m), idle)
			x.OK = x.OK && x.Health.OK
		}
		x.Provides = v.Provided(m)
	}
	return x
}

func (v *View) optionsOf(m *ext.Manifest) map[string]any {
	if options := v.Options[m.ID]; options != nil {
		return options
	}
	options, _ := ext.Resolve(m.Options, nil, m.ID)
	return options
}

func (v *View) Provided(m *ext.Manifest) []StatusProvide {
	var out []StatusProvide
	for _, k := range slices.Sorted(maps.Keys(m.Provides)) {
		if !m.Socketed(k) {
			url, _ := m.ProvideURL(k, v.optionsOf(m))
			out = append(out, StatusProvide{Contract: k, URL: url})
			continue
		}
		out = append(out, StatusProvide{Contract: k, Socket: v.P.Root + ext.SvcSocket(m.ID, k)})
	}
	return out
}

func Engine(ctx context.Context, e Env, v *View) (*engine.Extensions, error) {
	run := context.WithoutCancel(ctx)
	s := e.S
	s.Runner = sys.StopAfter{Runner: e.S.Runner, Stop: ctx}
	b := apply.New(run, s, v.P, e.Root)
	test := testhooks.Test(e.S.Getenv)
	k := &hostpkg.Packages{Ctx: run, S: s, P: v.P, Box: b, Inst: b.Instance, Test: test}
	eng := engine.NewExtensions(run, b, k)
	eng.S, eng.Stop = s, ctx
	eng.Cat = v.Cat
	return eng, nil
}

func (v *View) List() *List {
	out := &List{Extensions: []Entry{}}
	add := func(x Entry) {
		if inst, ok := v.State[x.ID]; ok {
			x.Installed = inst.Version
			if x.Status == "" {
				x.Status = inst.Status
			}
		}
		if v.Config != nil {
			in := v.Config[x.ID]
			x.Configured = &in
		}
		out.Extensions = append(out.Extensions, x)
	}
	for _, id := range v.Cat.IDs() {
		m := v.Cat[id]
		add(Entry{ID: id, Name: m.Name, Description: m.Description, Version: m.Version, Requires: m.Requires, Origin: m.Origin,
			Source: entrySource(m.Source), Risk: v.riskOf(m), Provides: provides(m), Latest: LatestOf(m.Source), Data: hasData(m)})
	}
	if v.fs != nil {
		for _, o := range apply.Outside(v.fs, v.Src, v.P) {
			if o.Problems == nil || v.Cat[o.ID] != nil {
				continue
			}
			x := Entry{ID: o.ID, Origin: ext.OriginOutside, Status: StatusBroken, Problem: strings.Join(o.Problems, "; "), Source: entrySource(o.Source)}
			if o.Manifest != nil {
				x.Name, x.Description, x.Version, x.Risk = o.Manifest.Name, o.Manifest.Description, o.Manifest.Version, v.riskOf(o.Manifest)
				x.Provides, x.Data = provides(o.Manifest), hasData(o.Manifest)
			}
			add(x)
		}
	}
	// a recorded extension the catalog lacks: an outside one read without root, or one whose tree is gone
	listed := map[string]bool{}
	for _, x := range out.Extensions {
		listed[x.ID] = true
	}
	unread := v.fs != nil && v.outsideUnread()
	for _, id := range v.State.IDs() {
		if listed[id] {
			continue
		}
		inst := v.State[id]
		x := Entry{ID: id, Version: inst.Version, Origin: inst.Origin}
		if x.Origin == "" {
			x.Origin = ext.OriginAbox
		}
		if m, err := inst.RecordedManifest(); err == nil {
			x.Name, x.Description, x.Requires, x.Risk, x.Provides, x.Data = m.Name, m.Description, m.Requires, v.riskOf(m), provides(m), hasData(m)
		}
		add(x)
		out.SourceNeedsRoot = out.SourceNeedsRoot || (unread && x.Origin == ext.OriginOutside)
	}
	slices.SortFunc(out.Extensions, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (v *View) outsideUnread() bool {
	_, err := v.fs.ReadDir(box.OutsideCatalog(v.P))
	return errors.Is(err, fs.ErrPermission)
}

func (v *View) Contracts() ext.ContractLookup {
	read := func(string) ([]byte, error) { return nil, fmt.Errorf("no file system") }
	if v.fs != nil {
		read = v.fs.ReadFile
	}
	return ext.KnownContracts(read, engine.ContractRegistry(v.P.Tree))
}

func (v *View) riskOf(m *ext.Manifest) *ext.Risk {
	if m == nil {
		return nil
	}
	r := m.Risk(v.Contracts())
	return &r
}

func entrySource(s *ext.Source) *EntrySource {
	if s == nil {
		return nil
	}
	return &EntrySource{Kind: s.Kind, Location: s.Location, Ref: s.Ref, Commit: s.Commit, Path: s.Path, Digest: s.Digest, AddedAt: s.AddedAt, Via: s.Via}
}

// Statuses: each of ids; with none, every installed extension and every removed one keeping something for a purge
// (which fails no status: only an id asked that is not installed does).
func (v *View) Statuses(ctx context.Context, e Env, ids []string) *Status {
	all := ids == nil
	if all {
		ids = v.State.IDs()
		for _, id := range v.Kept.IDs() {
			if _, installed := v.State[id]; !installed {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
	}
	root := e.Root
	b := apply.New(ctx, e.S, v.P, root)
	out := &Status{Extensions: []ExtStatus{}, OK: true}
	for _, id := range ids {
		x := v.StatusOf(ctx, e, b, id, root)
		x.Previous = KeptPrev(e.S.FS, box.OutsideCatalog(v.P), id)
		if x.Installed || !all {
			out.OK = out.OK && x.OK
		}
		out.Extensions = append(out.Extensions, x)
	}
	return out
}
