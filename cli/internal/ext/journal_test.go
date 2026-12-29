package ext

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// a converge's journal, asserted in converge order
func convergeJournal(gen int64, seq *int64, entries ...string) Journal {
	var j Journal
	for _, e := range entries {
		kind, key, _ := strings.Cut(e, " ")
		data := EntryData{}
		switch {
		case kind == KindPackage:
			data.Provenance = "created"
		case kind == KindCredential && strings.HasSuffix(key, "_db"):
			data.KeepWithData = true
		case kind == KindPackagedUnit:
			data.Enabled = true
		}
		j.Assert(Entry{Kind: kind, Key: key, Data: data}, gen, seq)
	}
	return j
}

func names(entries []Entry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Kind+" "+e.Key)
	}
	return out
}

// Remove, purge and sweep order: Compose project, agents' units, system units (a packaged unit before its package),
// /run folders, files and plugins, credentials, packages, apt sources, accounts after their units, groups last; newest
// first within each. A purge deletes the data, then images, credentials last.
func TestTheOrderOfARemoveAPurgeAndASweep(t *testing.T) {
	var seq int64
	j := convergeJournal(1, &seq, "folder /var/lib/x", "data-dir /var/lib/x", "image img:1", "dir ~/.config/x", "file /etc/abox/ext/x/a.conf",
		"credential x_db", "credential x_key", "unit abox-x.service", "unit abox-x.timer", "apt-source /etc/apt/keyrings/x.asc", "package x-server",
		"package x-client", "account x", "group x-data", "packaged-unit x-server.service", "subids abox-agent", "user-unit x-agent.service",
		"plugin x-oc", "plugin-config ~/.x/oc.json", "skill x", "agents agents", "run-dir /run/x")
	for _, c := range []struct {
		name string
		got  []Entry
		want []string
	}{
		{"remove", j.Phase(UndoRemove), []string{"user-unit x-agent.service", "packaged-unit x-server.service", "unit abox-x.timer",
			"unit abox-x.service", "run-dir /run/x", "agents agents", "skill x", "plugin-config ~/.x/oc.json", "plugin x-oc", "file /etc/abox/ext/x/a.conf",
			"credential x_key", "package x-client", "package x-server", "apt-source /etc/apt/keyrings/x.asc", "account x", "group x-data"}},
		{"purge", j.Phase(UndoPurge), []string{"data-dir /var/lib/x", "image img:1", "credential x_db"}},
	} {
		if got := names(c.got); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	for _, pair := range [][2]string{{"unit abox-x.service", "account x"}, {"packaged-unit x-server.service", "package x-server"},
		{"user-unit x-agent.service", "unit abox-x.service"}, {"package x-server", "apt-source /etc/apt/keyrings/x.asc"}, {"account x", "group x-data"}} {
		got := names(UndoOrder(j))
		if slices.Index(got, pair[0]) > slices.Index(got, pair[1]) {
			t.Errorf("%s is undone after %s: %q", pair[0], pair[1], got)
		}
	}

	// a sweep after an update at gen 2: unasserted entries go; data, a kept credential, the agents' folder and subids
	// stay, left
	for _, e := range []string{"folder /var/lib/x", "unit abox-x.service", "package x-server", "account x", "plugin x-oc", "skill x"} {
		kind, key, _ := strings.Cut(e, " ")
		old, _ := j.Get(kind, key)
		j.Assert(Entry{Kind: kind, Key: key, Data: old.Data}, 2, &seq)
	}
	j.Assert(Entry{Kind: KindUnit, Key: "abox-x-new.service"}, 2, &seq)
	undo, left := j.Sweep(2)
	if got, want := names(undo), []string{"user-unit x-agent.service", "packaged-unit x-server.service", "unit abox-x.timer", "run-dir /run/x",
		"agents agents", "plugin-config ~/.x/oc.json", "file /etc/abox/ext/x/a.conf", "credential x_key", "package x-client",
		"apt-source /etc/apt/keyrings/x.asc", "group x-data"}; !slices.Equal(got, want) {
		t.Errorf("the sweep's undo:\n got %q\nwant %q", got, want)
	}
	if got, want := names(left), []string{"data-dir /var/lib/x", "image img:1", "credential x_db", "subids abox-agent", "dir ~/.config/x"}; !slices.Equal(got, want) {
		t.Errorf("the sweep's left: %q, want %q", got, want)
	}
	j.MarkLeft(left)
	if undo, left := j.Sweep(2); len(left) != 0 || len(undo) != 11 {
		t.Errorf("a second sweep: %q %q", names(undo), names(left))
	}
	if undo, left := j.Without(undo).Sweep(3); !slices.Equal(names(left), []string{"folder /var/lib/x"}) ||
		!slices.Contains(names(undo), "unit abox-x-new.service") || slices.Contains(names(undo), "credential x_db") {
		t.Errorf("the next converge's sweep, the left ones left alone: %q %q", names(undo), names(left))
	}
	// asserting a left entry again takes it back
	j.Assert(Entry{Kind: KindCredential, Key: "x_db", Data: EntryData{KeepWithData: true}}, 3, &seq)
	if e, _ := j.Get(KindCredential, "x_db"); e.Data.Left || e.Gen != 3 || e.N != 6 {
		t.Errorf("retaken: %+v", e)
	}
	if j.Gen() != 3 || j.MaxN() != seq {
		t.Errorf("gen %d, n %d (seq %d)", j.Gen(), j.MaxN(), seq)
	}
}

// Rollback selects what the failed converge added, of kinds restored files do not bring back.
func TestTheRollbacksSelection(t *testing.T) {
	var seq int64
	snapshot := convergeJournal(1, &seq, "unit abox-x.service", "package x-server", "credential x_key", "plugin x-oc")
	high := seq
	now := slices.Clone(snapshot)
	for _, e := range []string{"unit abox-x.service", "package x-server"} { // asserted again by the failed converge
		kind, key, _ := strings.Cut(e, " ")
		now.Assert(Entry{Kind: kind, Key: key}, 2, &seq)
	}
	now.Drop(KindCredential, "x_key") // dropped and made again: a new n, but the snapshot holds it
	added := convergeJournal(2, &seq, "credential x_key", "package x-db", "apt-source /etc/apt/sources.list.d/x.list", "account x",
		"credential x_new", "plugin x-oc2", "plugin-config ~/.x/oc2.json", "image img:2", "unit abox-x-new.service", "data-dir /var/lib/x-new",
		"dir ~/.x-new", "hook up", "file /etc/abox/ext/x/new.conf")
	for _, e := range added {
		now.Assert(e, 2, &seq)
	}
	got := names(now.Rollback(snapshot, high))
	want := []string{"plugin-config ~/.x/oc2.json", "plugin x-oc2", "image img:2", "credential x_new", "package x-db",
		"apt-source /etc/apt/sources.list.d/x.list", "account x"}
	if !slices.Equal(got, want) {
		t.Errorf("the rollback undoes %q, want %q", got, want)
	}
	if got := now.Rollback(now, now.MaxN()); len(got) != 0 {
		t.Errorf("a snapshot that holds everything: %q", names(got))
	}
	if got := names(now.Rollback(nil, 0)); !slices.Contains(got, "package x-server") || slices.Contains(got, "unit abox-x.service") {
		t.Errorf("no snapshot journal: %q", got)
	}
}

// fakeBox: fails like the real box on what is gone; path and credential removals are idempotent.
type fakeBox struct {
	has   map[string]bool
	calls []string
	keep  map[string]bool
}

func (b *fakeBox) call(format string, args ...any) {
	b.calls = append(b.calls, fmt.Sprintf(format, args...))
}

func (b *fakeBox) gone(what string) bool {
	there := b.has[what]
	delete(b.has, what)
	return there
}

func (b *fakeBox) Systemctl(user bool, args ...string) error {
	b.call("systemctl user=%v %s", user, strings.Join(args, " "))
	if len(args) == 3 && args[0] == "disable" && !(b.has["active "+args[2]] && b.gone("active "+args[2])) {
		return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), sys.ErrUnitAbsent)
	}
	return nil
}
func (b *fakeBox) RemoveUnit(user bool, unit string) error {
	b.gone(fmt.Sprintf("unit user=%v %s", user, unit))
	return nil
}
func (b *fakeBox) RemoveTarget(target string) error { b.gone("file " + target); return nil }
func (b *fakeBox) RemoveFile(path string) error     { b.gone("file " + path); return nil }
func (b *fakeBox) RemoveBoxPath(path string) error  { b.gone("path " + path); return nil }
func (b *fakeBox) RemoveRunDir(path string) error {
	b.gone("path " + path)
	b.gone("path /run/private/" + strings.TrimPrefix(path, "/run/"))
	return nil
}
func (b *fakeBox) RemoveHomePath(path string) error   { b.gone("path " + path); return nil }
func (b *fakeBox) RemovePage(id string) error         { b.gone("page " + id); return nil }
func (b *fakeBox) RemoveData(dir string) error        { b.gone("data " + dir); return nil }
func (b *fakeBox) RemoveCredential(name string) error { b.gone("credential " + name); return nil }
func (b *fakeBox) KeepsPackage(name string) bool      { return b.keep["package "+name] }
func (b *fakeBox) RemovePackages(names []string) error {
	b.call("apt-get remove %s", strings.Join(names, " ")) // apt removes what is installed, and says the rest is not
	for _, n := range names {
		b.gone("package " + n)
	}
	return nil
}
func (b *fakeBox) Account(name string) (bool, bool) {
	return b.has["account "+name], b.has["group "+name]
}
func (b *fakeBox) DeleteAccount(name string, group bool) error {
	what := map[bool]string{false: "account ", true: "group "}[group] + name
	b.call("delete %s", what)
	if !b.gone(what) {
		return errors.New(what + " does not exist")
	}
	return nil
}
func (b *fakeBox) RemoveImage(ref string) { b.call("docker rmi %s", ref); b.gone("image " + ref) }
func (b *fakeBox) ComposeDown(project string) error {
	b.call("docker compose -p %s down", project)
	b.gone("compose " + project)
	return nil
}
func (b *fakeBox) KeepsPluginDir(dir string) bool { return b.keep["path "+dir] }
func (b *fakeBox) RemovePluginCache() error       { b.gone("cache"); return nil }
func (b *fakeBox) Info(string, ...any)            {}
func (b *fakeBox) Warn(f string, a ...any)        { b.call("warn "+f, a...) }

// Idempotence: each inverse run twice (crash, then retry) removes its object once and fails nothing the second time.
func TestEveryKindsInverseIsIdempotent(t *testing.T) {
	cases := map[string]struct {
		e   Entry
		has []string
	}{
		KindCompose:      {Entry{Kind: KindCompose, Key: "abox-x"}, []string{"compose abox-x"}},
		KindUserUnit:     {Entry{Kind: KindUserUnit, Key: "x.service"}, []string{"active x.service", "unit user=true x.service"}},
		KindUnit:         {Entry{Kind: KindUnit, Key: "abox-x.service"}, []string{"active abox-x.service", "unit user=false abox-x.service"}},
		KindPackagedUnit: {Entry{Kind: KindPackagedUnit, Key: "x.service", Data: EntryData{Enabled: true}}, []string{"active x.service"}},
		KindRunDir:       {Entry{Kind: KindRunDir, Key: "/run/x"}, []string{"path /run/x", "path /run/private/x"}},
		KindFile:         {Entry{Kind: KindFile, Key: "~/.config/x/a"}, []string{"file ~/.config/x/a"}},
		KindPlugin:       {Entry{Kind: KindPlugin, Key: "x-oc", Data: EntryData{SHA256: "a", Dir: "~/.x/oc"}}, []string{"path ~/.x/oc", "cache"}},
		KindPluginConfig: {Entry{Kind: KindPluginConfig, Key: "~/.x/oc.json"}, []string{"path ~/.x/oc.json"}},
		KindPage:         {Entry{Kind: KindPage, Key: "x"}, []string{"page x"}},
		KindSkill:        {Entry{Kind: KindSkill, Key: "x"}, nil},
		KindAgents:       {Entry{Kind: KindAgents, Key: AgentsKey}, nil},
		KindDataDir:      {Entry{Kind: KindDataDir, Key: "/var/lib/x"}, []string{"data /var/lib/x"}},
		KindImage:        {Entry{Kind: KindImage, Key: "img:1"}, []string{"image img:1"}},
		KindCredential:   {Entry{Kind: KindCredential, Key: "x_key"}, []string{"credential x_key"}},
		KindPackage:      {Entry{Kind: KindPackage, Key: "x-server", Data: EntryData{Provenance: "created"}}, []string{"package x-server"}},
		KindAptSource:    {Entry{Kind: KindAptSource, Key: "/etc/apt/keyrings/x.asc"}, []string{"file /etc/apt/keyrings/x.asc"}},
		KindAccount:      {Entry{Kind: KindAccount, Key: "x"}, []string{"account x"}},
		KindGroup:        {Entry{Kind: KindGroup, Key: "x-data"}, []string{"group x-data"}},
		KindDir:          {Entry{Kind: KindDir, Key: "~/.config/x"}, nil},
		KindFolder:       {Entry{Kind: KindFolder, Key: "/var/lib/x"}, nil},
		KindSubids:       {Entry{Kind: KindSubids, Key: "abox-agent"}, nil},
	}
	for _, k := range kinds {
		c, ok := cases[k.Name]
		if !ok {
			t.Errorf("no case for the kind %s", k.Name)
			continue
		}
		if k.About == "" || k.Inverse == nil || !slices.Contains([]string{UndoRemove, UndoPurge, UndoNever}, k.Undo) {
			t.Errorf("the kind %s: %+v", k.Name, k)
		}
		t.Run(k.Name, func(t *testing.T) {
			b := &fakeBox{has: map[string]bool{}}
			for _, h := range c.has {
				b.has[h] = true
			}
			for run := 1; run <= 2; run++ {
				r := &Replay{Box: b}
				done, err := r.Run([]Entry{c.e})
				if err != nil || len(done) != 1 {
					t.Fatalf("run %d: %v %+v (calls %q)", run, err, done, b.calls)
				}
				if len(b.has) != 0 {
					t.Fatalf("run %d left %v", run, b.has)
				}
			}
		})
	}
	// inverses that decline: a held or pre-existing package, a used plugin folder, a packaged unit abox did not enable
	b := &fakeBox{has: map[string]bool{"package shared": true, "package admins": true, "path ~/.x/shared": true, "active x.service": true,
		"account y": true, "group y": true}, keep: map[string]bool{"package shared": true, "path ~/.x/shared": true}}
	r := &Replay{Box: b}
	if _, err := r.Run(UndoOrder([]Entry{{N: 1, Kind: KindPackage, Key: "shared", Data: EntryData{Provenance: "created"}},
		{N: 2, Kind: KindPackage, Key: "admins", Data: EntryData{Provenance: "pre-existing"}},
		{N: 3, Kind: KindPlugin, Key: "x-oc", Data: EntryData{Dir: "~/.x/shared"}}, {N: 4, Kind: KindPackagedUnit, Key: "x.service"},
		{N: 5, Kind: KindAccount, Key: "y"}})); err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"package shared": true, "package admins": true, "path ~/.x/shared": true, "active x.service": true, "group y": true}; !reflect.DeepEqual(b.has, want) {
		t.Errorf("left: %v, want %v (calls %q)", b.has, want, b.calls)
	}
	if want := []string{"delete account y"}; !slices.Equal(b.calls, want) {
		t.Errorf("only the account: %q", b.calls)
	}
}

// One kind, two uses: a plugin's configuration file and an extension's MCP folder (engine's mcpFolder) are both its.
func TestThePluginConfigKindSaysBothItsUses(t *testing.T) {
	k, _ := KindOf(KindPluginConfig)
	for _, want := range []string{"a plugin's configuration file", "MCP servers' folder (~/.ID/" + MCPDir + "/)"} {
		if !strings.Contains(k.About, want) {
			t.Errorf("the kind %s says %q, not %q", k.Name, k.About, want)
		}
	}
}

// After-steps: one daemon-reload then reset-failed; packages in one apt-get after the units; a failure stops after the
// done tiers.
func TestAReplaysAfterSteps(t *testing.T) {
	b := &fakeBox{has: map[string]bool{"active a.service": true, "active b.service": true, "unit user=false a.service": true,
		"unit user=false b.service": true, "package p": true, "package q": true}}
	var seq int64
	j := convergeJournal(1, &seq, "unit a.service", "unit b.service", "package p", "package q")
	done, err := (&Replay{Box: b}).Run(j.Phase(UndoRemove))
	want := []string{"systemctl user=false disable --now b.service", "systemctl user=false disable --now a.service", "systemctl user=false daemon-reload",
		"systemctl user=false reset-failed b.service", "systemctl user=false reset-failed a.service", "apt-get remove q p"}
	if err != nil || len(done) != 4 || !slices.Equal(b.calls, want) {
		t.Errorf("%v %d\n got %q\nwant %q", err, len(done), b.calls, want)
	}
	b = &fakeBox{has: map[string]bool{"account x": true}}
	j = convergeJournal(1, &seq, "unit a.service", "account x", "account x-gone")
	b.has["account x-gone"] = false
	r := &Replay{Box: failing{b}}
	done, err = r.Run(j.Phase(UndoRemove))
	if err == nil || !strings.Contains(err.Error(), "account x") || len(done) != 1 || done[0].Key != "a.service" {
		t.Errorf("a failure: %v %+v", err, done)
	}
	if _, err := (&Replay{Box: b}).Run([]Entry{{Kind: "socket", Key: "x"}}); err == nil || !strings.Contains(err.Error(), `"socket"`) {
		t.Errorf("an unknown kind: %v", err)
	}
}

type failing struct{ *fakeBox }

func (f failing) DeleteAccount(name string, group bool) error { return errors.New("userdel failed") }

// The box's n: the instance manifest's journal_n, or a record's journal's when it is ahead.
func TestTheBoxsN(t *testing.T) {
	doc, err := box.ReadInstance([]byte(`{"journal_n": 7}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := JournalSeq(doc); n != 7 {
		t.Fatalf("journal_n: %d", n)
	}
	seq := int64(7)
	ahead := State{"x": {V: RecordVersion, Journal: convergeJournal(1, &seq, "unit abox-x.service", "file /etc/abox/ext/x/x.conf")}}
	if n := JournalSeq(doc, ahead); n != 9 {
		t.Fatalf("a journal ahead: %d", n)
	}
	SetJournalSeq(doc, 42)
	if JournalSeq(doc) != 42 {
		t.Fatalf("set: %d", JournalSeq(doc))
	}
	data, _ := doc.Marshal()
	if back, err := box.ReadInstance(data); err != nil || JournalSeq(back) != 42 {
		t.Fatalf("written: %s %v", data, err)
	}
}

// A remnant sits beside installed records: KeptOf reads it, StateOf never; a new install replaces it.
func TestARemnantIsKeptBesideTheInstalledRecords(t *testing.T) {
	remnant := Installed{V: RecordVersion, Origin: OriginOutside, Version: "1.0.0", Status: StatusRemoved, Digest: "sha256:d",
		Journal: Journal{{N: 1, Kind: KindDataDir, Key: "/var/lib/ext-test", Undo: UndoPurge, Gen: 1},
			{N: 2, Kind: KindCredential, Key: "ext_test_db", Data: EntryData{KeepWithData: true}, Undo: UndoPurge, Gen: 1}}}
	installed := State{"ext-dep": {V: RecordVersion, Origin: OriginOutside, Version: "0.1.0", Status: StatusInstalled}}
	doc := &box.Instance{}
	if err := SetRecords(doc, installed, State{"ext-test": remnant}); err != nil {
		t.Fatal(err)
	}
	if doc.Extensions["ext-test"] == nil {
		t.Fatalf("written %+v", doc.Extensions)
	}
	if s, err := StateOf(doc); err != nil || len(s) != 1 || s["ext-dep"].Status != StatusInstalled {
		t.Errorf("a remnant read as installed: %+v %v", s, err)
	}
	kept, err := KeptOf(doc)
	if err != nil || !reflect.DeepEqual(kept, State{"ext-test": remnant}) {
		t.Fatalf("the remnants %+v %v", kept, err)
	}
	if dirs, _, creds := kept["ext-test"].Purges(); !slices.Equal(dirs, []string{"/var/lib/ext-test"}) || !slices.Equal(creds, []string{"ext_test_db"}) {
		t.Errorf("purges %q %q", dirs, creds)
	}
	installed["ext-test"] = Installed{V: RecordVersion, Version: "1.0.0", Status: StatusFailed}
	if err := SetRecords(doc, installed, kept); err != nil {
		t.Fatal(err)
	}
	if back, err := KeptOf(doc); err != nil || len(back) != 0 {
		t.Errorf("the remnant stayed beside the new record: %+v %v", back, err)
	}
	if err := SetRecords(doc, State{}, State{}); err != nil || doc.Extensions != nil {
		t.Errorf("no record left: %+v %v", doc.Extensions, err)
	}
}
