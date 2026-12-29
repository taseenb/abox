package ext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The effect journal: every effect the engine performs for an extension is one entry of its record's journal, with what
// undoing it needs. An update's sweep, a remove, a purge and an upgrade's rollback are each a reverse replay. A new
// kind of effect is a new entry kind, not a record field with its own removal code.

// Entry is one effect: kind, key within the kind, what its inverse needs, when it runs (Undo) and the converge that
// last asserted it (Gen). N grows per box and is never reused (journal_n), so entries order globally.
type Entry struct {
	N    int64     `json:"n"`
	Kind string    `json:"kind"`
	Key  string    `json:"key"`
	Data EntryData `json:"data,omitzero"`
	Undo string    `json:"undo"`
	Gen  int64     `json:"gen"`
}

// EntryData: what an entry's inverse and the record's views need, by kind.
type EntryData struct {
	// Left: an update no longer makes it and left it (purge or never entry); asserting it takes it back.
	Left         bool              `json:"left,omitempty"`
	Provenance   string            `json:"provenance,omitempty"`     // package: created, or pre-existing (never removed)
	KeepWithData bool              `json:"keep_with_data,omitempty"` // credential: removed only by a purge
	SHA256       string            `json:"sha256,omitempty"`         // plugin: the pin its runtime was unpacked from
	Dir          string            `json:"dir,omitempty"`            // plugin: its runtime's folder (~/.ID/…)
	Harness      string            `json:"harness,omitempty"`        // plugin: the harness it is given to
	Enabled      bool              `json:"enabled,omitempty"`        // packaged-unit: abox enabled it (it was not active)
	Path         []string          `json:"path,omitempty"`           // agents: the folders on their PATH
	Env          map[string]string `json:"env,omitempty"`            // agents: their variables
	Owner        int               `json:"owner,omitempty"`          // data-dir: the uid that owns it (data.owners), 0 root
}

// When an entry's inverse runs: at a remove (and a purge), only at a purge, or never.
const (
	UndoRemove = "remove"
	UndoPurge  = "purge"
	UndoNever  = "never"
)

// The kinds of effect.
const (
	KindUnit         = "unit"
	KindUserUnit     = "user-unit"
	KindFile         = "file"
	KindDir          = "dir"
	KindPackage      = "package"
	KindAptSource    = "apt-source"
	KindPackagedUnit = "packaged-unit"
	KindAccount      = "account"
	KindGroup        = "group"
	KindRunDir       = "run-dir"
	KindFolder       = "folder"
	KindSubids       = "subids"
	KindCredential   = "credential"
	KindDataDir      = "data-dir"
	KindPlugin       = "plugin"
	KindPluginConfig = "plugin-config"
	KindSkill        = "skill"
	KindAgents       = "agents"
	KindImage        = "image"
	KindCompose      = "compose"
	KindPage         = "page"
)

// The keys of the kinds with one entry per record.
const (
	AgentsKey = "agents"
	// DevKey: KindAgents's entry for the person's account (its own home and uid), undone as the agents'.
	DevKey = "dev"
)

// The namespace families SetNames keeps: the accounts and groups, or the folders.
const (
	FamilyAccounts = "accounts"
	FamilyFolders  = "folders"
)

// Kind is one kind of effect: when its inverse runs, its Tier in a replay (lower first; newest first within a tier, so
// a service stops before what it runs as goes), whether a rollback undoes it, and its inverse. Every inverse is
// idempotent.
type Kind struct {
	Name     string
	Undo     string
	Tier     int
	Rollback bool
	About    string
	Inverse  func(r *Replay, e Entry) error
}

var kinds = []Kind{
	{KindCompose, UndoRemove, 0, false, "a Compose project (its compose.yaml; key abox-ID): taken down, its orphans with it (Docker not running: said)",
		func(r *Replay, e Entry) error { return r.Box.ComposeDown(e.Key) }},
	{KindUserUnit, UndoRemove, 2, false, "a unit of the agents' user manager: disabled and stopped, its file removed, one daemon-reload after",
		func(r *Replay, e Entry) error {
			// the agents' user manager may not run: its answers do not count
			_ = r.Box.Systemctl(true, "disable", "--now", e.Key)
			if err := r.Box.RemoveUnit(true, e.Key); err != nil {
				return err
			}
			r.After("user daemon-reload", func() error { _ = r.Box.Systemctl(true, "daemon-reload"); return nil })
			return nil
		}},
	{KindUnit, UndoRemove, 3, false, "a system unit abox wrote: disabled and stopped, its file and its global record removed, one daemon-reload, then its failed state reset",
		func(r *Replay, e Entry) error {
			r.warnSystemctl("disable", "--now", e.Key)
			if err := r.Box.RemoveUnit(false, e.Key); err != nil {
				return err
			}
			r.After("daemon-reload", func() error { return r.Box.Systemctl(false, "daemon-reload") })
			// reset-failed fails on a unit with no failed state
			r.After("reset-failed "+e.Key, func() error { _ = r.Box.Systemctl(false, "reset-failed", e.Key); return nil })
			return nil
		}},
	{KindPackagedUnit, UndoRemove, 3, false, "a unit an extension's package ships (packages.units): disabled when abox enabled it (it was not active)",
		func(r *Replay, e Entry) error {
			if e.Data.Enabled {
				r.warnSystemctl("disable", "--now", e.Key)
			}
			return nil
		}},
	{KindRunDir, UndoRemove, 4, false, "/run/ID, which RuntimeDirectoryPreserve=yes keeps after the units stop (and /run/private/ID under DynamicUser=): removed (a release harness's emptied, Undoer.RemoveRunDir)",
		func(r *Replay, e Entry) error { return r.Box.RemoveRunDir(e.Key) }},
	{KindFile, UndoRemove, 5, false, "a file a manifest names (its target: ~/…, /etc/abox/…, /opt/abox/…): removed, with its global record",
		func(r *Replay, e Entry) error { return r.Box.RemoveTarget(e.Key) }},
	{KindPlugin, UndoRemove, 5, true, "a harness plugin: its runtime's folder (unless another plugin's) and, once no plugin is left, the extension's cache",
		func(r *Replay, e Entry) error {
			if e.Data.Dir != "" && !r.Box.KeepsPluginDir(e.Data.Dir) {
				if err := r.Box.RemoveHomePath(e.Data.Dir); err != nil {
					return err
				}
			}
			r.Box.Info("plugin %s removed", e.Key)
			r.After("plugins' cache", func() error { return r.Box.RemovePluginCache() })
			return nil
		}},
	{KindPluginConfig, UndoRemove, 5, true, "a path in the agents' home (the key): a plugin's configuration file (its target) or an extension's MCP servers' folder (~/.ID/mcp/), removed with what it holds",
		func(r *Replay, e Entry) error { return r.Box.RemoveHomePath(e.Key) }},
	{KindPage, UndoRemove, 5, false, "an extension's page, /etc/abox/pages/ID (key: the id): its folder removed with what is left in it, after its files",
		func(r *Replay, e Entry) error { return r.Box.RemovePage(e.Key) }},
	{KindSkill, UndoRemove, 5, false, "a harness skill: the next render leaves it out",
		func(r *Replay, e Entry) error { return nil }},
	{KindAgents, UndoRemove, 5, false, "the agents' PATH and environment (key agents) and the person's (key dev): the units that give them render again without them",
		func(r *Replay, e Entry) error { return nil }},
	{KindDataDir, UndoPurge, 6, false, "a data folder (data.dirs): deleted by a purge, after the final backup",
		func(r *Replay, e Entry) error { return r.Box.RemoveData(e.Key) }},
	{KindImage, UndoPurge, 7, true, "a container image (capabilities.docker.images): removed by a purge when present (docker rmi)",
		func(r *Replay, e Entry) error { r.Box.RemoveImage(e.Key); return nil }},
	{KindCredential, UndoRemove, 8, true, "a sealed credential: removed (by a purge only when kept with the data)",
		func(r *Replay, e Entry) error { return r.Box.RemoveCredential(e.Key) }},
	{KindPackage, UndoRemove, 9, true, "an apt package: removed once after the replay's units when abox installed it (created) and no other extension holds it, apt-get -s first",
		func(r *Replay, e Entry) error {
			if e.Data.Provenance == "created" && !r.Box.KeepsPackage(e.Key) {
				r.Batch("packages", e.Key, r.Box.RemovePackages)
			}
			return nil
		}},
	{KindAptSource, UndoRemove, 10, true, "the apt key or source list abox wrote for an extension's repository (its path): removed",
		func(r *Replay, e Entry) error { return r.Box.RemoveFile(e.Key) }},
	{KindAccount, UndoRemove, 11, true, "a system account of the extension's namespace: deleted when present (userdel takes its own group)",
		func(r *Replay, e Entry) error {
			if account, _ := r.Box.Account(e.Key); account {
				return r.Box.DeleteAccount(e.Key, false)
			}
			return nil
		}},
	{KindGroup, UndoRemove, 12, true, "a system group of the extension's namespace: deleted when present, after the accounts",
		func(r *Replay, e Entry) error {
			if _, group := r.Box.Account(e.Key); group {
				return r.Box.DeleteAccount(e.Key, true)
			}
			return nil
		}},
	{KindDir, UndoNever, 13, false, "a folder of the agents' home and of the person's (agents.dirs): left on the box",
		func(r *Replay, e Entry) error { return nil }},
	{KindFolder, UndoNever, 13, false, "a folder of the namespace the extension made (/var/lib/ID …): left on the box but as data",
		func(r *Replay, e Entry) error { return nil }},
	{KindSubids, UndoNever, 13, false, "the agents' subordinate ids (agents.subids; key: the agents' account): left on the box",
		func(r *Replay, e Entry) error { return nil }},
}

func KindOf(name string) (Kind, bool) {
	for _, k := range kinds {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// UndoOf: when an entry is undone: a credential kept with the data only by a purge, else its kind's.
func UndoOf(kind string, data EntryData) string {
	if kind == KindCredential && data.KeepWithData {
		return UndoPurge
	}
	if k, ok := KindOf(kind); ok {
		return k.Undo
	}
	return UndoNever
}

// Undoer is the box an inverse acts on. Each method is idempotent: what is already gone is no error.
type Undoer interface {
	// Systemctl runs systemctl (the agents' user manager when user); sys.ErrUnitAbsent for a unit already gone.
	Systemctl(user bool, args ...string) error
	RemoveUnit(user bool, unit string) error
	RemoveTarget(target string) error
	RemoveFile(path string) error
	RemoveBoxPath(path string) error
	// RemoveRunDir removes /run/ID and /run/private/ID; a release harness's /run/ID, while the box stays, is emptied
	// instead (the other harnesses' units hide it: removing it would lift their wall until they restart).
	RemoveRunDir(path string) error
	RemovePage(id string) error
	// RemoveHomePath removes a path under the agents' home, no link followed.
	RemoveHomePath(path string) error
	RemoveData(dir string) error
	RemoveCredential(name string) error
	// KeepsPackage: another extension holds the package, which stays.
	KeepsPackage(name string) bool
	// RemovePackages removes the packages; when apt-get -s shows it would take another, they stay.
	RemovePackages(names []string) error
	Account(name string) (account, group bool)
	DeleteAccount(name string, group bool) error
	RemoveImage(ref string)
	// ComposeDown takes a Compose project down by its labels, orphans included.
	ComposeDown(project string) error
	KeepsPluginDir(dir string) bool
	RemovePluginCache() error
	Info(format string, args ...any)
	// Warn says what failed and did not stop the replay.
	Warn(format string, args ...any)
}

// Replay undoes entries on a box in the given order, running each tier's after-steps (daemon-reload, package removal)
// once its last entry is undone.
type Replay struct {
	Box   Undoer
	after []afterStep
}

type afterStep struct {
	key   string
	run   func() error
	items []string
	batch func([]string) error
}

// After runs run once per key when the replay leaves the current tier.
func (r *Replay) After(key string, run func() error) {
	for _, a := range r.after {
		if a.key == key {
			return
		}
	}
	r.after = append(r.after, afterStep{key: key, run: run})
}

// Batch adds item to key's batch, run once when the replay leaves the current tier.
func (r *Replay) Batch(key, item string, run func([]string) error) {
	for i, a := range r.after {
		if a.key == key {
			r.after[i].items = append(r.after[i].items, item)
			return
		}
	}
	r.after = append(r.after, afterStep{key: key, items: []string{item}, batch: run})
}

// warnSystemctl: a failed stop or disable warns (the replay goes on); a unit already gone is fine.
func (r *Replay) warnSystemctl(args ...string) {
	if err := r.Box.Systemctl(false, args...); err != nil && !errors.Is(err, sys.ErrUnitAbsent) {
		r.Box.Warn("%v", err)
	}
}

func (r *Replay) flush() error {
	steps := r.after
	r.after = nil
	for _, a := range steps {
		var err error
		if a.batch != nil {
			err = a.batch(a.items)
		} else {
			err = a.run()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Run undoes entries in order and returns those undone: on an error, the finished tiers (the rest stay for a retry).
func (r *Replay) Run(entries []Entry) ([]Entry, error) {
	var done, tier []Entry
	at := -1
	for _, e := range entries {
		k, ok := KindOf(e.Kind)
		if !ok {
			return done, fmt.Errorf("the journal's entry %d is of a kind this abox does not know (%q)", e.N, e.Kind)
		}
		if k.Tier != at {
			if err := r.flush(); err != nil {
				return done, err
			}
			done, tier, at = append(done, tier...), nil, k.Tier
		}
		if err := k.Inverse(r, e); err != nil {
			return done, fmt.Errorf("%s %s: %w", e.Kind, e.Key, err)
		}
		tier = append(tier, e)
	}
	if err := r.flush(); err != nil {
		return done, err
	}
	return append(done, tier...), nil
}

// Journal is an extension's entries, in the order they were first made.
type Journal []Entry

// Gen: the generation of the journal's last converge.
func (j Journal) Gen() int64 {
	var g int64
	for _, e := range j {
		g = max(g, e.Gen)
	}
	return g
}

// MaxN: the journal's highest n.
func (j Journal) MaxN() int64 {
	var n int64
	for _, e := range j {
		n = max(n, e.N)
	}
	return n
}

func (j Journal) Index(kind, key string) int {
	return slices.IndexFunc(j, func(e Entry) bool { return e.Kind == kind && e.Key == key })
}

func (j Journal) Has(kind, key string) bool { return j.Index(kind, key) >= 0 }

func (j Journal) Get(kind, key string) (Entry, bool) {
	if i := j.Index(kind, key); i >= 0 {
		return j[i], true
	}
	return Entry{}, false
}

// Assert records e at gen: an existing entry of e's kind and key takes e's data and gen (its n stays) and is no longer
// left; a new one takes the next n from *seq (no seq: 0, numbered at the write by State.Number). Its undo is its kind's
// unless e names one.
func (j *Journal) Assert(e Entry, gen int64, seq *int64) {
	if e.Undo == "" {
		e.Undo = UndoOf(e.Kind, e.Data)
	}
	e.Gen = gen
	e.Data.Left = false
	if i := j.Index(e.Kind, e.Key); i >= 0 {
		e.N = (*j)[i].N
		(*j)[i] = e
		return
	}
	e.N = 0
	if seq != nil {
		*seq++
		e.N = *seq
	}
	*j = append(*j, e)
}

// Holds: the journal has e as Assert would make it, ignoring gen and n (an empty list or map is none).
func (j Journal) Holds(e Entry) bool {
	had, ok := j.Get(e.Kind, e.Key)
	if !ok {
		return false
	}
	if e.Undo == "" {
		e.Undo = UndoOf(e.Kind, e.Data)
	}
	e.Data.Left = false
	e.N, e.Gen = had.N, had.Gen
	a, errA := json.Marshal(had)
	b, errB := json.Marshal(e)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// Number gives unnumbered entries the box's next n in order and says whether it numbered one.
func (s State) Number(seq *int64) bool {
	numbered := false
	for _, id := range s.IDs() {
		for i, e := range s[id].Journal {
			if e.N == 0 {
				*seq++
				s[id].Journal[i].N = *seq
				numbered = true
			}
		}
	}
	return numbered
}

// SetNames makes a namespace family's entries exactly names, kinds from kindOf; others are dropped (nothing undone).
func (j *Journal) SetNames(family string, names []string, gen int64, kindOf func(name string) string) {
	j.AddNames(names, gen, kindOf)
	kinds := map[string]bool{KindAccount: true, KindGroup: true}
	if family == FamilyFolders {
		kinds = map[string]bool{KindFolder: true, KindRunDir: true}
	}
	*j = slices.DeleteFunc(*j, func(e Entry) bool {
		return kinds[e.Kind] && (!slices.Contains(names, e.Key) || kindOf(e.Key) != e.Kind)
	})
}

// AddNames asserts an entry of each name at gen.
func (j *Journal) AddNames(names []string, gen int64, kindOf func(name string) string) {
	for _, n := range names {
		k := kindOf(n)
		e, ok := j.Get(k, n)
		if !ok {
			e = Entry{Kind: k, Key: n}
		}
		j.Assert(e, gen, nil)
	}
}

// AccountKind: an account's kind when one exists (userdel takes its own group), else a group's.
func AccountKind(present []NamespaceAccount) func(name string) string {
	return func(name string) string {
		for _, a := range present {
			if a.Name == name && !a.Group {
				return KindAccount
			}
		}
		for _, a := range present {
			if a.Name == name {
				return KindGroup
			}
		}
		return KindAccount
	}
}

// FolderKind: /run/ID's own kind, else the other folders'.
func FolderKind(dir string) string {
	if strings.HasPrefix(dir, "/run/") {
		return KindRunDir
	}
	return KindFolder
}

// Drop removes the entry of kind and key (nothing undone).
func (j *Journal) Drop(kind, key string) {
	*j = slices.DeleteFunc(*j, func(e Entry) bool { return e.Kind == kind && e.Key == key })
}

// Without: the journal less the entries (by n).
func (j Journal) Without(entries []Entry) Journal {
	return slices.DeleteFunc(slices.Clone(j), func(e Entry) bool {
		return slices.ContainsFunc(entries, func(o Entry) bool { return o.N == e.N && o.Kind == e.Kind && o.Key == e.Key })
	})
}

// UndoOrder: entries in replay order: by tier (Compose project, units, files, packages, accounts last), newest first
// within a tier.
func UndoOrder(entries []Entry) []Entry {
	out := slices.Clone(entries)
	tier := func(e Entry) int {
		if k, ok := KindOf(e.Kind); ok {
			return k.Tier
		}
		return len(kinds)
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		if ta, tb := tier(a), tier(b); ta != tb {
			return ta - tb
		}
		switch {
		case a.N > b.N:
			return -1
		case a.N < b.N:
			return 1
		}
		return 0
	})
	return out
}

// Sweep: what a successful converge at gen takes off: older entries it did not assert again, split into undo (undone at
// a remove) and left (purge and never entries), each in replay order.
func (j Journal) Sweep(gen int64) (undo, left []Entry) {
	for _, e := range j {
		switch {
		case e.Gen >= gen, e.Data.Left:
		case e.Undo == UndoRemove:
			undo = append(undo, e)
		default:
			left = append(left, e)
		}
	}
	return UndoOrder(undo), UndoOrder(left)
}

// Phase: the entries a replay of phase undoes, in replay order.
func (j Journal) Phase(phase string) []Entry {
	var out []Entry
	for _, e := range j {
		if e.Undo == phase {
			out = append(out, e)
		}
	}
	return UndoOrder(out)
}

// Rollback: what a failed upgrade's rollback undoes before restoring the snapshot's files: entries newer than the
// snapshot's highest n, absent from its journal, of the kinds files do not bring back (packages, apt sources, accounts,
// credentials, plugins, images), in replay order.
func (j Journal) Rollback(snapshot Journal, snapshotMax int64) []Entry {
	var out []Entry
	for _, e := range j {
		if k, ok := KindOf(e.Kind); ok && k.Rollback && e.N > snapshotMax && !snapshot.Has(e.Kind, e.Key) {
			out = append(out, e)
		}
	}
	return UndoOrder(out)
}

// MarkLeft marks the entries left on the box.
func (j Journal) MarkLeft(entries []Entry) {
	for _, e := range entries {
		if i := j.Index(e.Kind, e.Key); i >= 0 {
			j[i].Data.Left = true
		}
	}
}

// SeqKey: the instance manifest's highest n given to a journal entry on this box.
const SeqKey = "journal_n"

// JournalSeq: the box's highest n: journal_n, or a record's own when ahead.
func JournalSeq(in *box.Instance, states ...State) int64 {
	n := in.JournalN
	for _, s := range states {
		for _, inst := range s {
			n = max(n, inst.Journal.MaxN())
		}
	}
	return n
}

// SetJournalSeq records n as the box's highest.
func SetJournalSeq(in *box.Instance, n int64) { in.JournalN = n }
