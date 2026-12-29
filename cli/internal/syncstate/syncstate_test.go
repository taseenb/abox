package syncstate

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// base is the last sync's manifest, local and box what each side holds now.
func TestThreeWayTable(t *testing.T) {
	m := func(kv ...string) Manifest {
		out := Manifest{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	for _, c := range []struct {
		name              string
		base, local, box  Manifest
		push, pull, clash []string
	}{
		{"unchanged", m("a/SKILL.md", "1"), m("a/SKILL.md", "1"), m("a/SKILL.md", "1"), nil, nil, nil},
		{"changed here only", m("a/SKILL.md", "1"), m("a/SKILL.md", "2"), m("a/SKILL.md", "1"), []string{"a/SKILL.md"}, nil, nil},
		{"new here only", m(), m("a/SKILL.md", "2"), m(), []string{"a/SKILL.md"}, nil, nil},
		{"changed on the box only", m("a/SKILL.md", "1"), m("a/SKILL.md", "1"), m("a/SKILL.md", "3"), nil, []string{"a/SKILL.md"}, nil},
		{"changed on both", m("a/SKILL.md", "1"), m("a/SKILL.md", "2"), m("a/SKILL.md", "3"), nil, nil, []string{"a/SKILL.md"}},
		{"changed alike on both", m("a/SKILL.md", "1"), m("a/SKILL.md", "2"), m("a/SKILL.md", "2"), nil, nil, nil},
		{"removed here", m("a/SKILL.md", "1"), m(), m("a/SKILL.md", "1"), []string{"a/SKILL.md"}, nil, nil},
		{"removed on the box", m("a/SKILL.md", "1"), m("a/SKILL.md", "1"), m(), nil, []string{"a/SKILL.md"}, nil},
		{"removed on both", m("a/SKILL.md", "1"), m(), m(), nil, nil, nil},
		{"removed here, changed on the box", m("a/SKILL.md", "1"), m(), m("a/SKILL.md", "3"), nil, nil, []string{"a/SKILL.md"}},
		{"first sync, both new and different", m(), m("a/SKILL.md", "2"), m("a/SKILL.md", "3"), nil, nil, []string{"a/SKILL.md"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := Three(c.base, c.local, c.box)
			if !slices.Equal(p.Push, c.push) || !slices.Equal(p.Pull, c.pull) || !slices.Equal(p.Conflicts, c.clash) {
				t.Fatalf("plan %+v, want push %v pull %v conflicts %v", p, c.push, c.pull, c.clash)
			}
		})
	}
}

// What both sides share after a sync: what moved as its source has it, what is the same on both, and for a conflict that
// stays the last shared hash.
func TestSharedIsWhatTheSyncLeaves(t *testing.T) {
	base := Manifest{"sent": "0", "removed": "0", "conflict": "0"}
	local := Manifest{"sent": "1", "conflict": "1", "same": "5"}
	box := Manifest{"sent": "0", "brought": "2", "removed": "0", "conflict": "2", "same": "5"}
	got := Plan{Push: []string{"removed", "sent"}, Pull: []string{"brought"}, Conflicts: []string{"conflict"}}.Shared(base, local, box)
	want := Manifest{"sent": "1", "brought": "2", "conflict": "0", "same": "5"}
	if !maps.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestResolve(t *testing.T) {
	p := Plan{Push: []string{"a/x"}, Conflicts: []string{"b/SKILL.md"}}
	// no --prefer and no terminal: nothing changes, and the message says why
	got, err := Resolve(p, "", nil)
	if !errors.Is(err, ErrUnresolved) || !got.Empty() {
		t.Fatalf("no prefer, no terminal: %+v %v", got, err)
	}
	if !strings.Contains(err.Error(), "--prefer local|box") || !strings.Contains(err.Error(), "nothing was synced") {
		t.Fatalf("the message: %v", err)
	}
	got, err = Resolve(p, PreferLocal, nil)
	if err != nil || !slices.Equal(got.Push, []string{"a/x", "b/SKILL.md"}) || got.Conflicts != nil {
		t.Fatalf("prefer local: %+v %v", got, err)
	}
	got, err = Resolve(p, PreferBox, nil)
	if err != nil || !slices.Equal(got.Pull, []string{"b/SKILL.md"}) || !slices.Equal(got.Push, []string{"a/x"}) {
		t.Fatalf("prefer box: %+v %v", got, err)
	}
	got, err = Resolve(p, "", func(key string) (string, error) { return PreferBox, nil })
	if err != nil || !slices.Equal(got.Pull, []string{"b/SKILL.md"}) {
		t.Fatalf("asked: %+v %v", got, err)
	}
	if _, err := Resolve(p, "both", nil); err == nil {
		t.Fatal("a bad --prefer is refused")
	}
}

func TestBackupKeepsPathsAndSkipsTheAbsent(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.MkdirAll(filepath.Join(from, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "a", "SKILL.md"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Backup(sys.OSFS{NoSync: true}, from, to, []string{"a/SKILL.md", "b/SKILL.md"}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(to, "a", "SKILL.md")); err != nil || string(data) != "one" {
		t.Fatalf("the backup: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(to, "b")); !os.IsNotExist(err) {
		t.Fatal("an absent file is not backed up")
	}
	if s := Stamp(time.Date(2026, 12, 1, 9, 8, 7, 0, time.UTC)); s != "20261201T090807Z" {
		t.Fatal(s)
	}
}

func TestStateFileRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "box", "skills.json")
	fsys := sys.OSFS{NoSync: true}
	m, err := Load(fsys, file)
	if err != nil || len(m) != 0 {
		t.Fatalf("a missing state is empty: %v %v", m, err)
	}
	want := Manifest{"a/SKILL.md": Hash([]byte("x"))}
	if err := Save(fsys, file, want); err != nil {
		t.Fatal(err)
	}
	if m, err = Load(fsys, file); err != nil || m["a/SKILL.md"] != want["a/SKILL.md"] || m.Digest() != want.Digest() {
		t.Fatalf("round trip: %v %v", m, err)
	}
	if (Manifest{}).Digest() == want.Digest() {
		t.Fatal("digests differ")
	}
}

// The conflict's question: l and b choose a side, s and Ctrl-D cancel the sync, an unknown answer asks again (a few
// times, then cancels), Ctrl-C passes through; an asker's cancel ends Resolve with nothing settled.
func TestAskChoosesASideOrCancels(t *testing.T) {
	for _, c := range []struct {
		name    string
		answers []string
		fail    error
		want    string
		err     error
		asked   int
	}{
		{"skip", []string{"s"}, nil, "", ErrCancelled, 1},
		{"skip, as a word", []string{" Skip "}, nil, "", ErrCancelled, 1},
		{"a typo, then local", []string{"x", "l"}, nil, PreferLocal, nil, 2},
		{"box", []string{"b"}, nil, PreferBox, nil, 1},
		{"unknown answers only", []string{"x", "y", "z", "l"}, nil, "", ErrCancelled, 3},
		{"Ctrl-C", nil, sys.ErrInterrupted, "", sys.ErrInterrupted, 1},
		{"Ctrl-D", nil, sys.ErrNoInput, "", ErrCancelled, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &systest.FakePrompter{Answers: c.answers, Fail: c.fail}
			got, err := Ask(p, "config.json", "box-1")
			if got != c.want || !errors.Is(err, c.err) || (c.err == nil && err != nil) || len(p.Questions) != c.asked {
				t.Fatalf("got %q %v after %d questions", got, err, len(p.Questions))
			}
			if q := p.Questions[0]; !strings.HasPrefix(q, "config.json changed here and on box-1.") || !strings.Contains(q, "[s]kip cancels the sync") {
				t.Fatalf("the question: %q", q)
			}
		})
	}
	p := Plan{Push: []string{"a/x"}, Conflicts: []string{"b/SKILL.md", "c/SKILL.md"}}
	asked := 0
	got, err := Resolve(p, "", func(string) (string, error) { asked++; return "", ErrCancelled })
	if !errors.Is(err, ErrCancelled) || !got.Empty() || asked != 1 {
		t.Fatalf("a cancel: %+v %v (asked %d)", got, err, asked)
	}
}
