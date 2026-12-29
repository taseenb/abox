package engine

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/taseenb/abox/cli/internal/ext"

	"github.com/taseenb/abox/cli/internal/sys"
)

type countingFS struct {
	sys.FS
	path          string
	reads, writes int
	failAt        int // the write that fails (0: none)
}

func (c *countingFS) ReadFile(path string) ([]byte, error) {
	if path == c.path {
		c.reads++
	}
	return c.FS.ReadFile(path)
}

func (c *countingFS) WriteFileAs(path string, data []byte, mode fs.FileMode, uid, gid int) error {
	if path == c.path {
		if c.writes++; c.writes == c.failAt {
			return errors.New("injected")
		}
	}
	return c.FS.WriteFileAs(path, data, mode, uid, gid)
}

// One extension added: the manifest is read once for the journal, once per phase for the engine's readers, once for
// the person's account (apply.Box.Dev, kept), and every changing step still writes it before acting.
func TestAnExtensionAddReadsTheManifestOncePerPhase(t *testing.T) {
	c := &countingFS{FS: sys.OSFS{NoSync: true}}
	w := newExtWorldOn(t, c)
	c.path = w.p.Instance
	d := w.desired(extTestConfig)
	c.reads, c.writes = 0, 0
	w.mustApply(d)
	if c.reads != 12 || c.writes != 13 {
		t.Errorf("ext add: %d reads, %d writes; want 12 and 13", c.reads, c.writes)
	}
}

func smallExt(w *extWorld, v string, both bool) {
	w.edit("ext-test", func(m map[string]any) {
		for _, k := range []string{"packages", "credentials", "provides", "checks", "agents", "repo"} {
			delete(m, k)
		}
		m["version"] = v
		m["services"] = map[string]any{"ext-test": map[string]any{"run": []any{"/bin/true"}, "type": "oneshot"}}
		m["data"] = map[string]any{"dirs": []any{"/var/lib/ext-test"}}
		if !both {
			m["files"] = m["files"].([]any)[:1]
		}
	})
}

// A re-converge making nothing new writes the manifest twice: the generation before the sweep, then the record; step
// entries are written ahead only when new or changed.
func TestAReconvergeWritesTheJournalOnce(t *testing.T) {
	c := &countingFS{FS: sys.OSFS{NoSync: true}}
	w := newExtWorldOn(t, c)
	c.path = w.p.Instance
	d := w.desired(extTestConfig)
	smallExt(w, "1.0.0", true)
	w.mustApply(d)
	before := w.state()["ext-test"].Journal
	if err := w.e.update("ext-test", func(inst *ext.Installed) { inst.Status = ext.StatusFailed }); err != nil {
		t.Fatal(err)
	}
	c.writes = 0
	w.mustApply(d)
	if c.writes != 2 {
		t.Errorf("a re-converge wrote the manifest %d times, want 2", c.writes)
	}
	after := w.state()["ext-test"].Journal
	if len(after) != len(before) {
		t.Fatalf("journal %+v, was %+v", after, before)
	}
	for i, e := range after {
		if b := before[i]; e.Kind != b.Kind || e.Key != b.Key || e.N != b.N || e.Gen != b.Gen+1 {
			t.Errorf("entry %+v, was %+v", e, b)
		}
	}
}

// A converge stopped at any manifest write, then rerun, ends like an uninterrupted one.
func TestAConvergeStoppedAtAnyWriteEndsAsOneThatWasNot(t *testing.T) {
	type entry struct{ kind, key string }
	end := func(c *countingFS, w *extWorld) []entry {
		inst := w.state()["ext-test"]
		var out []entry
		for _, e := range inst.Journal {
			if e.Gen != inst.Journal.Gen() {
				t.Errorf("an entry of an older generation: %+v", e)
			}
			out = append(out, entry{e.Kind, e.Key})
		}
		if inst.Status != ext.StatusInstalled || there(t, filepath.Join(w.home, ".config/ext-test/agent.json")) {
			t.Errorf("status %s, the dropped file there: %v", inst.Status, there(t, filepath.Join(w.home, ".config/ext-test/agent.json")))
		}
		return out
	}
	world := func() (*countingFS, *extWorld) {
		c := &countingFS{FS: sys.OSFS{NoSync: true}}
		w := newExtWorldOn(t, c)
		c.path = w.p.Instance
		smallExt(w, "1.0.0", true)
		w.mustApply(w.desired(extTestConfig))
		smallExt(w, "1.1.0", false)
		c.writes = 0
		return c, w
	}
	c, w := world()
	w.mustApply(w.desired(extTestConfig))
	want, writes := end(c, w), c.writes
	for k := 1; k <= writes; k++ {
		c, w := world()
		c.failAt = k
		if err := w.e.Apply(w.desired(extTestConfig)); err == nil {
			t.Fatalf("write %d: the apply did not stop", k)
		}
		c.failAt = 0
		w.mustApply(w.desired(extTestConfig))
		if got := end(c, w); !slices.Equal(got, want) {
			t.Errorf("stopped at write %d of %d: %v, want %v", k, writes, got, want)
		}
	}
}
