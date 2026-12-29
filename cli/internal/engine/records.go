package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

const SummaryFile = "extensions.json"

func (e *Extensions) stopped(err error) error {
	if e.Stop != nil && e.Stop.Err() != nil && !errors.Is(err, sys.ErrInterrupted) {
		return fmt.Errorf("%w (%v)", sys.ErrInterrupted, err)
	}
	return err
}

func (e *Extensions) update(id string, change func(inst *ext.Installed)) error {
	return e.B.Record(func(in *box.Instance) error { return e.edit(in, id, change) })
}

// edit changes id's record (an installed record replaces its remnant).
func (e *Extensions) edit(in *box.Instance, id string, change func(inst *ext.Installed)) error {
	s, kept, err := RecordsOf(in)
	if err != nil {
		return err
	}
	inst := s[id]
	change(&inst)
	inst.V = ext.RecordVersion
	s[id] = inst
	delete(kept, id)
	return writeRecords(in, s, kept)
}

// RecordsOf returns the installed records and the removed extensions' remnants.
func RecordsOf(in *box.Instance) (s, kept ext.State, err error) {
	if s, err = ext.StateOf(in); err != nil {
		return nil, nil, err
	}
	if kept, err = ext.KeptOf(in); err != nil {
		return nil, nil, err
	}
	return s, kept, nil
}

// writeRecords writes s and the kept remnants, numbering new entries from the box's next n (journal_n).
func writeRecords(in *box.Instance, s, kept ext.State) error {
	seq := ext.JournalSeq(in, s, kept)
	numbered := s.Number(&seq)
	if kept.Number(&seq) || numbered {
		ext.SetJournalSeq(in, seq)
	}
	return ext.SetRecords(in, s, kept)
}

// forgetAll writes the global records of what a replay took away (undoBox.forget).
func forgetAll(in *box.Instance, forget []func(in *box.Instance)) {
	for _, f := range forget {
		f(in)
	}
}

func (e *Extensions) resolve(target string) (ext.Target, string, error) {
	return e.resolveAt(target, e.B.Agents().Home)
}

// resolveAt: resolve with ~ the given account's home.
func (e *Extensions) resolveAt(target, home string) (ext.Target, string, error) {
	t, err := ext.CheckTarget(target)
	if err != nil {
		return t, "", err
	}
	base := map[string]string{"/etc/abox": e.P.Etc, "/opt/abox": e.P.Tree, "~": home}[t.Root]
	if base == "" {
		return t, "", fmt.Errorf("%s: no home for the agents' account", target)
	}
	return t, filepath.Join(base, filepath.FromSlash(t.Rel)), nil
}

func (e *Extensions) missing(id string, inst ext.Installed) []string {
	var out []string
	r := inst.All()
	if e.Pkgs != nil {
		var names []string
		for _, p := range r.Packages {
			names = append(names, p.Name)
		}
		have := e.Pkgs.InstalledSet(names...)
		for _, p := range r.Packages {
			if !have[p.Name] {
				out = append(out, "package "+p.Name)
			}
		}
	}
	for _, f := range r.Files {
		if _, path, err := e.resolve(f); err != nil || !exists(e.S.FS, path) {
			out = append(out, "file "+f)
		}
	}
	// an unsealed supplied credential is not missing: the admin seals it; units start without it
	m := ext.RecordedOr(inst, e.Cat[id])
	for _, c := range r.Credentials {
		if !e.B.Store.Has(c) && (m == nil || !m.Credentials[c].Supplied) {
			out = append(out, "credential "+c)
		}
	}
	for _, u := range r.Units {
		if !exists(e.S.FS, filepath.Join(e.P.Systemd, u)) {
			out = append(out, "unit "+u)
		}
	}
	for _, u := range r.UserUnits {
		if !exists(e.S.FS, filepath.Join(e.B.Agents().Home, ".config", "systemd", "user", u)) {
			out = append(out, "user unit "+u)
		}
	}
	return append(out, e.missingPlugins(id, inst)...)
}

func exists(f sys.FS, path string) bool {
	_, err := f.Lstat(path)
	return err == nil
}

func dirIn(files sys.FS, path string) bool {
	info, err := files.Stat(path)
	return err == nil && info.IsDir()
}

func sleepOr(sleep func(time.Duration)) func(time.Duration) {
	if sleep != nil {
		return sleep
	}
	return time.Sleep
}

type Summary struct {
	Extensions map[string]SummaryEntry `json:"extensions"`
}

type SummaryEntry struct {
	Version string            `json:"version"`
	Options map[string]any    `json:"options"`
	Prepare []string          `json:"prepare,omitempty"`
	Path    []string          `json:"path,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Notice: its manifest's notice, added to agentd's cost lines while installed.
	Notice string `json:"notice,omitempty"`
	// Page: its page's title and allowed operations (read by the web server and its broker).
	Page *SummaryPage `json:"page,omitempty"`
}

type SummaryPage struct {
	Title string   `json:"title"`
	Ops   []string `json:"ops"`
	// Harness: the page of the harness whose admin tree the box keeps, which may write that tree
	Harness bool `json:"harness,omitempty"`
	// OwnHarness: a release harness's page, which may read its own harness's sign-in (harness.signin with its own id)
	OwnHarness bool `json:"own_harness,omitempty"`
	// Subscription: a harness's subscription provider, whose key its page may seal (provider.login with that id)
	Subscription string `json:"subscription,omitempty"`
}

func (e *Extensions) WriteSummary() error { return e.writeSummary(e.desired()) }

// desired: the extensions and options the config asks for (a refused option leaves that one out).
func (e *Extensions) desired() ext.Desired {
	desired, _ := ext.DesiredOf(e.Cat, e.B.ProviderConfig())
	return desired
}

func (e *Extensions) writeSummary(desired ext.Desired) error {
	state, err := e.State()
	if err != nil {
		return err
	}
	e.dropPrevTrees(state)
	if err := e.writeOpsOf(state); err != nil {
		return err
	}
	dest := filepath.Join(e.P.Etc, SummaryFile)
	if len(state) == 0 {
		return e.removePath(dest)
	}
	sum := Summary{Extensions: map[string]SummaryEntry{}}
	// an extension whose change failed in this apply keeps the entry it had (as pruneSummary keeps it)
	var old Summary
	if data, err := e.S.FS.ReadFile(dest); err == nil {
		_ = json.Unmarshal(data, &old)
	}
	active := ""
	if cfg := e.B.ProviderConfig(); cfg != nil {
		if m := ext.ActiveHarnessIn(state, cfg.Harness); m != nil {
			active = m.ID
		}
	}
	admin := adminTreeHarness(state, active)
	for _, id := range state.IDs() {
		inst := state[id]
		if !inst.Settled() {
			if entry, ok := old.Extensions[id]; ok {
				sum.Extensions[id] = entry
			}
			continue
		}
		entry := SummaryEntry{Version: inst.Version, Options: desired[id]}
		if entry.Options == nil {
			entry.Options = map[string]any{}
		}
		if m := e.Cat[id]; m != nil {
			entry.Notice = m.Notice
			if m.Repo != nil {
				entry.Prepare = m.Repo.Prepare
			}
		}
		if a := inst.All().Agents; a != nil {
			entry.Path, entry.Env = a.Path, a.Env
		}
		if m := e.Cat[id]; m != nil && m.HasPage() {
			entry.Page = summaryPage(m, admin)
		}
		sum.Extensions[id] = entry
	}
	data, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if old, err := e.S.FS.ReadFile(dest); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return e.B.WriteRoot(dest, data, 0o644)
}

// adminTreeHarness: the harness whose admin tree the box keeps: the default (active) when it keeps one, else the first
// other installed harness that does (apply's adminHarness, adminfiles.LocateTree with no word); "" none.
func adminTreeHarness(state ext.State, active string) string {
	for _, m := range ext.InstalledHarnesses(state, active) {
		if m.HarnessProfile().Admin != nil {
			return m.ID
		}
	}
	return ""
}

// summaryPage: m's page summary; harness is set only for the page of admin, the harness whose admin tree the box keeps
// (the default's, or another installed harness's beside a default that keeps none), which alone may write that tree
// (security: never another trusted harness's page). A harness's page names its subscription provider, the one provider
// whose key it may seal, and reads its own sign-in (own_harness), whether or not it is the default or keeps an admin
// tree (a harness that keeps none was refused its sign-in).
func summaryPage(m *ext.Manifest, admin string) *SummaryPage {
	return &SummaryPage{Title: m.Name, Ops: m.PageOps(), Harness: ext.IsHarness(m) && m.ID == admin, OwnHarness: ext.IsHarness(m),
		Subscription: ext.PageSubscription(m)}
}

func (e *Extensions) pruneSummary() error {
	dest := filepath.Join(e.P.Etc, SummaryFile)
	data, err := e.S.FS.ReadFile(dest)
	if err != nil {
		return nil
	}
	var sum Summary
	if err := json.Unmarshal(data, &sum); err != nil {
		return err
	}
	state, err := e.State()
	if err != nil {
		return err
	}
	changed := false
	for id := range sum.Extensions {
		if _, ok := state[id]; !ok {
			delete(sum.Extensions, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if len(sum.Extensions) == 0 {
		return e.removePath(dest)
	}
	out, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	return e.B.WriteRoot(dest, append(out, '\n'), 0o644)
}

type placeholders struct {
	options map[string]any
	home    string
	uid     string
}

func (v placeholders) render(text string) (string, error) {
	return ext.Fill(text, ext.Values{Options: v.options, Home: v.home, UID: v.uid})
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
