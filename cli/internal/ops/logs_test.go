package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// No link is followed; a name that could leave the folder is refused before any lookup and never echoed.

func (w *credWorld) logFile(name, text string, age time.Duration) string {
	w.t.Helper()
	dir := w.d.P.LogDir
	if err := os.MkdirAll(dir, 0o750); err != nil {
		w.t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		w.t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		w.t.Fatal(err)
	}
	return path
}

func (w *credWorld) logsList() *LogList {
	w.t.Helper()
	a, line := w.ask("logs.list", `null`)
	if !a.OK {
		w.t.Fatalf("logs.list: %s", line)
	}
	return a.Result.(*LogList)
}

func TestTheLogFilesAreListedNewestFirst(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	if l := w.logsList(); len(l.Files) != 0 || l.Total != 0 {
		t.Fatalf("a box with no log folder: %+v", l)
	}
	w.logFile("install-20261101T000000Z.log", "installed\n", 72*time.Hour)
	w.logFile("upgrade-20261119T000000Z.log", "upgraded\n", 2*time.Hour)
	w.logFile("doctor-20261120T000000Z.log", "all ok\n", time.Hour)
	w.logFile("admin.jsonl", `{"op":"limits.set"}`+"\n", 30*time.Minute)
	w.logFile("notes.txt", "x\n", 10*time.Minute)
	dir := w.d.P.LogDir
	for link, target := range map[string]string{"latest.log": "upgrade-20261119T000000Z.log", "latest-doctor.log": filepath.Join(dir, "doctor-20261120T000000Z.log"),
		"elsewhere.log": "/etc/passwd"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "old"), 0o750); err != nil {
		t.Fatal(err)
	}
	l := w.logsList()
	var got []string
	for _, f := range l.Files {
		latest := ""
		if f.Latest {
			latest = " latest"
		}
		got = append(got, fmt.Sprintf("%s %s %d%s", f.Name, f.Kind, f.Size, latest))
		if _, err := time.Parse(time.RFC3339, f.Time); err != nil || !strings.HasSuffix(f.Time, "Z") {
			t.Errorf("%s's time %q", f.Name, f.Time)
		}
	}
	want := []string{
		"notes.txt other 2",
		"admin.jsonl audit 20",
		"doctor-20261120T000000Z.log doctor 7 latest",
		"upgrade-20261119T000000Z.log upgrade 9 latest",
		"install-20261101T000000Z.log install 10",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || l.Total != 5 || l.Dir != dir {
		t.Errorf("logs.list:\n%s\n(total %d, dir %s)", strings.Join(got, "\n"), l.Total, l.Dir)
	}

	// at most 200, the newest
	for i := range 210 {
		w.logFile(fmt.Sprintf("doctor-2026101%03dT000000Z.log", i), "ok\n", time.Duration(100+i)*time.Hour)
	}
	if l = w.logsList(); len(l.Files) != 200 || l.Total != 215 || l.Files[0].Name != "notes.txt" {
		t.Errorf("200 of 215: %d of %d, first %s", len(l.Files), l.Total, l.Files[0].Name)
	}
}

func TestALogFileIsReadFromItsEndMasked(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	var b strings.Builder
	for i := 1; i <= 800; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	b.WriteString("token " + ghToken + "\n")
	b.WriteString(strings.Repeat("x", 5000) + "\n")
	w.logFile("upgrade-20261119T000000Z.log", b.String(), time.Hour)
	read := func(args string) *LogRead {
		t.Helper()
		a, line := w.ask("logs.read", args)
		if !a.OK {
			t.Fatalf("logs.read %s: %s", args, line)
		}
		if strings.Contains(line, ghToken) {
			t.Errorf("the answer holds the token")
		}
		return a.Result.(*LogRead)
	}
	r := read(`{"name":"upgrade-20261119T000000Z.log"}`)
	if len(r.Lines) != 500 || !r.More || r.Kind != "upgrade" || r.Lines[0] != "line 303" || r.Lines[498] != "token [MASKED]" {
		t.Errorf("the last 500: %d lines, more %v, first %q, %q", len(r.Lines), r.More, r.Lines[0], r.Lines[498])
	}
	if last := r.Lines[499]; len(last) > 4096+len("…") || !strings.HasSuffix(last, "…") {
		t.Errorf("a long line is not cut: %d bytes", len(last))
	}
	if r = read(`{"name":"upgrade-20261119T000000Z.log","lines":2000}`); len(r.Lines) != 802 || r.More || r.Lines[0] != "line 1" {
		t.Errorf("the whole file: %d lines, more %v", len(r.Lines), r.More)
	}

	if !raceDetector { // 3 MiB: read by the run without the race detector
		big := strings.Repeat(strings.Repeat("y", 1023)+"\n", 3<<10)
		w.logFile("install-20261101T000000Z.log", "first\n"+big+"last\n", 2*time.Hour)
		if r = read(`{"name":"install-20261101T000000Z.log","lines":2000}`); len(r.Lines) != 1024 || !r.More || r.Lines[1023] != "last" ||
			r.Lines[0] != strings.Repeat("y", 1023) {
			t.Errorf("3 MiB: %d lines, more %v", len(r.Lines), r.More)
		}
	}

	dir := w.d.P.LogDir
	if err := os.Symlink("upgrade-20261119T000000Z.log", filepath.Join(dir, "latest.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "old"), 0o750); err != nil {
		t.Fatal(err)
	}
	for args, kind := range map[string]Kind{
		`{"name":"../../etc/secretword"}`:                       KindBadRequest,
		`{"name":"old/secretword.log"}`:                         KindBadRequest,
		`{"name":".."}`:                                         KindBadRequest,
		`{"name":"secret\u0000word.log"}`:                       KindBadRequest,
		`{"name":""}`:                                           KindBadRequest,
		`{"name":"secretword.log"}`:                             KindRefused,
		`{"name":"latest.log"}`:                                 KindRefused,
		`{"name":"old"}`:                                        KindRefused,
		`{"name":"upgrade-20261119T000000Z.log","lines":0.5}`:   KindBadRequest,
		`{"name":"upgrade-20261119T000000Z.log","lines":2001}`:  KindBadRequest,
		`{"name":"upgrade-20261119T000000Z.log","lines":-1}`:    KindBadRequest,
		`{"name":"upgrade-20261119T000000Z.log","follow":true}`: KindBadRequest,
	} {
		if a, line := w.ask("logs.read", args); a.OK || a.Error.Kind != kind || strings.Contains(line, "secretword") {
			t.Errorf("%s: %s", args, line)
		}
	}
}
