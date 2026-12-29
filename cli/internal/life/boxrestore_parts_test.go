package life

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/backup"
)

// A part that this abox does not restore is said under "did not come back".
func TestARestoreSaysThePartsItLeaves(t *testing.T) {
	w, dest := restoreWorld(t)
	withPart(t, dest, "abox/opencode")
	if err := w.restore(dest, false, nil); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if out := w.out.String(); !strings.Contains(out, "did not come back: the archive's abox/opencode: this abox does not restore this part") {
		t.Errorf("no line for the part:\n%s", out)
	}
}

// withPart rewrites the archive at p with a part named name added to its manifest (and its checksum line).
func withPart(t *testing.T, p, name string) {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "manifest.json" {
			var m backup.Manifest
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			m.Parts = append(m.Parts, backup.Part{Name: name})
			if data, err = json.Marshal(m); err != nil {
				t.Fatal(err)
			}
			h.Size = int64(len(data))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out.Bytes())
	if err := os.WriteFile(p+".sha256", []byte(hex.EncodeToString(sum[:])+"  "+filepath.Base(p)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The restore shows a line per part, then what did not come back as warnings; what it says of each part (the archive's
// contents, what came back, what was kept) is the details. A failed part is a ✗ line, and the box stays paused.
func TestBoxRestoreShowsALinePerPart(t *testing.T) {
	for _, failed := range []bool{false, true} {
		w, dest := restoreWorld(t)
		s, b, details := w.quietSession()
		p := &shown{}
		var applied error
		if failed {
			applied = errors.New("boom")
		}
		k := &BoxRestore{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"),
			Apply: func() error { return applied }, Progress: p, Hint: "abox -b vm "}
		err := k.Run()
		if (err != nil) != failed {
			t.Fatalf("failed %v: %v", failed, err)
		}
		sync := "✓ config sync"
		if failed {
			sync = "✗ config sync"
		}
		want := []string{"✓ archive checked: " + dest, "✓ box on standby, agentd stopped", "✓ credentials",
			"✓ the admin's configuration, prompts and admin files", "✓ the outside catalog", sync, "✓ extension ext-a's data",
			"✓ extension ext-b's data", "✓ agentd's state", "✓ agentd restarted", "! did not come back: repository secret o/r TOKEN"}
		if len(p.lines) < len(want) {
			t.Fatalf("lines %q", p.lines)
		}
		for i, line := range want {
			if !strings.HasPrefix(p.lines[i], line) {
				t.Errorf("failed %v: line %d %q, want %q", failed, i, p.lines[i], line)
			}
		}
		last := p.lines[len(p.lines)-1]
		if paused := last == "! the box is on standby: abox -b vm doctor, then abox -b vm standby off"; paused != failed {
			t.Errorf("failed %v: the last line %q", failed, last)
		}
		if w.out.Len() != 0 || !strings.Contains(details.String(), "  parts: abox/admin ") || !strings.Contains(details.String(), "   came back: ") {
			t.Errorf("shown %q, details %q", w.out.String(), details.String())
		}
	}
}

// A dry run shows what the archive holds and changes nothing.
func TestABoxRestoreDryRunShowsTheArchive(t *testing.T) {
	w, dest := restoreWorld(t)
	s, b, _ := w.quietSession()
	p := &shown{}
	k := &BoxRestore{Ctx: context.Background(), S: s, P: w.p, B: b, AdminHome: filepath.Join(w.root, "home/tester"), DryRun: true, Progress: p}
	if err := k.Run(); err != nil {
		t.Fatal(err)
	}
	out := w.out.String()
	if !slices.Equal(p.lines, []string{"✓ archive checked: " + dest}) || !strings.HasPrefix(out, "  made by abox ") ||
		!strings.Contains(out, ", from this box, ") || !strings.Contains(out, "\n  credential: provider zai's API key (provider_zai)\n") ||
		!strings.HasSuffix(out, "\ndry run: nothing was changed\n") {
		t.Errorf("lines %q, shown:\n%s", p.lines, out)
	}
	if _, err := os.Lstat(w.p.Paused); err == nil {
		t.Error("a dry run paused the box")
	}
}

// The archives a restore can name: the box's folder's and the admin's home's, newest first; an extension's is none.
func TestTheBoxArchivesAreListedNewestFirst(t *testing.T) {
	w, newest := restoreWorld(t)
	home := filepath.Join(w.root, "home/tester")
	w.now = w.now.Add(-48 * time.Hour)
	older, err := w.backup(home, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.engine().ExtBackup("ext-a", home); err != nil {
		t.Fatal(err)
	}
	s, _ := w.session()
	var got []string
	for _, a := range BoxArchives(s, w.p, home) {
		got = append(got, a.Path)
		if a.Size == 0 || !strings.HasPrefix(a.Note(), "2026-11-") || !strings.Contains(a.Note(), " · abox ") {
			t.Errorf("%s: %d %q", a.Path, a.Size, a.Note())
		}
	}
	if !slices.Equal(got, []string{newest, older}) {
		t.Errorf("archives %q, want %q", got, []string{newest, older})
	}
}
