package life

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

type accountWorld struct {
	t        *testing.T
	run      *systest.FakeRunner
	passwd   map[string]string // name -> passwd row
	groups   map[string]string // gid -> name
	userdel  int               // failures left before userdel succeeds
	slept    []time.Duration
	a        *Account
	out, err bytes.Buffer
	p        box.Paths
	record   *sys.InstanceFile
}

func newAccountWorld(t *testing.T) *accountWorld {
	t.Helper()
	w := &accountWorld{t: t, run: &systest.FakeRunner{}, passwd: map[string]string{}, groups: map[string]string{"1000": "tester"}}
	root := t.TempDir()
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	w.passwd["tester"] = "tester:x:1000:1000::" + root + "/home/tester:/bin/bash"
	w.run.On("getent", "passwd").Responds(func(c sys.Cmd) sys.Result {
		for name, row := range w.passwd {
			f := strings.Split(row, ":")
			if name == c.Args[1] || f[2] == c.Args[1] {
				return sys.Result{Stdout: []byte(row + "\n")}
			}
		}
		return sys.Result{ExitCode: 2}
	})
	w.run.On("getent", "group").Responds(func(c sys.Cmd) sys.Result {
		if name, ok := w.groups[c.Args[1]]; ok {
			return sys.Result{Stdout: []byte(name + ":x:" + c.Args[1] + ":\n")}
		}
		return sys.Result{ExitCode: 2}
	})
	w.run.On("useradd").Responds(func(c sys.Cmd) sys.Result {
		name, home, comment := c.Args[len(c.Args)-1], "", ""
		for i, a := range c.Args[:len(c.Args)-1] {
			switch a {
			case "--home-dir":
				home = c.Args[i+1]
			case "--comment":
				comment = c.Args[i+1]
			}
		}
		uid := map[string]string{"abox": "1001", "abox-web": "999", "abox-dev": "1003"}[name]
		if uid == "" {
			uid = "1002"
		}
		w.passwd[name] = name + ":x:" + uid + ":" + uid + ":" + comment + ":" + home + ":/usr/sbin/nologin"
		w.groups[uid] = name
		return sys.Result{}
	})
	w.run.On("userdel").Responds(func(c sys.Cmd) sys.Result {
		if w.userdel > 0 {
			w.userdel--
			return sys.Result{ExitCode: 8, Stderr: []byte("userdel: user abox is currently used by process 4242\n")}
		}
		delete(w.passwd, c.Args[len(c.Args)-1])
		return sys.Result{}
	})
	w.run.On("id", "-u").Responds(func(c sys.Cmd) sys.Result {
		if row, ok := w.passwd[c.Args[1]]; ok {
			return sys.Result{Stdout: []byte(strings.Split(row, ":")[2] + "\n")}
		}
		return sys.Result{ExitCode: 1}
	})
	w.run.On("loginctl")
	w.run.On("systemctl", "is-active").Exits(3)
	w.run.On("systemctl")
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(string) string { return "" },
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
	w.a = &Account{Ctx: context.Background(), S: s, P: p, Box: apply.New(context.Background(), s, p, false), Test: true,
		Out: &w.out, Err: &w.err, Sleep: func(d time.Duration) { w.slept = append(w.slept, d) }}
	w.record = initInstance(t, s, p, "tester", root+"/home/tester")
	return w
}

func (w *accountWorld) manifest() string {
	data, _ := os.ReadFile(w.p.Instance)
	return string(data)
}

func TestEnsureCreatesTheAccountAndRecordsIt(t *testing.T) {
	w := newAccountWorld(t)
	acct, err := w.a.Ensure(w.record)
	if err != nil {
		t.Fatal(err)
	}
	home := w.p.Root + "/home/abox"
	if acct != (ServiceAccount{Name: "abox", UID: "1001", Group: "abox", Home: home}) {
		t.Fatalf("%+v", acct)
	}
	if !w.run.Called("useradd --create-home --home-dir " + home + " --shell /usr/sbin/nologin --user-group --comment abox-service-account abox") {
		t.Errorf("calls: %v", w.run.Calls())
	}
	if w.run.Called("loginctl enable-linger abox") || w.run.Called("id -nG abox") {
		t.Errorf("the sandbox enables no linger and clears no group: %v", w.run.Calls())
	}
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o750 {
		t.Errorf("home: %v %v", info, err)
	}
	want := "\n== creating service account abox\n   service account abox (uid 1001), home " + home + ", no password, nologin\n"
	if w.out.String() != want {
		t.Errorf("out %q", w.out.String())
	}
	m := w.manifest()
	for _, s := range []string{`"name": "abox"`, `"uid": 1001`, `"marker": "abox-service-account"`, `"kind": "account-home"`} {
		if !strings.Contains(m, s) {
			t.Errorf("no %s in\n%s", s, m)
		}
	}
	w.out.Reset()
	again, err := w.a.Ensure(w.record)
	if err != nil || again != acct || w.out.String() != "   reusing abox service account abox\n" {
		t.Errorf("%+v %v %q", again, err, w.out.String())
	}
}

func TestEnsureNeverAdoptsAnUnmarkedAccount(t *testing.T) {
	w := newAccountWorld(t)
	w.passwd["abox"] = "abox:x:1001:1001:somebody else:/home/abox:/bin/bash"
	acct, err := w.a.Ensure(w.record)
	if err != nil || acct.Name != "abox-2" {
		t.Fatalf("%+v %v", acct, err)
	}
	if !strings.Contains(w.passwd["abox"], "somebody else") {
		t.Error("the unmarked account was changed")
	}
	// a recorded account that lost its marker is not adopted: the next free name
	w.passwd["abox-2"] = "abox-2:x:1002:1002:changed:/home/abox-2:/bin/bash"
	if got := w.a.Pick(); got != "abox-3" {
		t.Errorf("pick %q", got)
	}
}

func TestRemoveRemovesOnlyTheRecordedAccountAndRetries(t *testing.T) {
	w := newAccountWorld(t)
	if _, err := w.a.Ensure(w.record); err != nil {
		t.Fatal(err)
	}
	if err := w.a.Remove("tester"); err == nil || !strings.Contains(err.Error(), "does not record it") {
		t.Fatalf("an unrecorded account: %v", err)
	}
	if _, ok := w.passwd["tester"]; !ok {
		t.Fatal("the admin was removed")
	}
	w.out.Reset()
	w.userdel = 2
	before := len(w.run.Calls())
	if err := w.a.Remove("abox"); err != nil {
		t.Fatal(err)
	}
	calls := w.run.Calls()[before:]
	var logged []string
	for _, c := range calls {
		if strings.HasPrefix(c, "loginctl") || strings.HasPrefix(c, "systemctl") {
			logged = append(logged, c)
		}
	}
	if strings.Join(logged, "\n") != "loginctl disable-linger abox\nsystemctl stop user@1001.service\nsystemctl is-active --quiet user@1001.service" {
		t.Errorf("calls %q", logged)
	}
	if len(w.slept) != 2 || w.slept[0] != time.Second || w.out.String() != "   removed service account abox\n" {
		t.Errorf("slept %v out %q", w.slept, w.out.String())
	}
	if _, ok := w.passwd["abox"]; ok {
		t.Error("still there")
	}
	if err := w.a.Remove("abox"); err != nil {
		t.Errorf("gone: %v", err)
	}
}

func TestRemoveGivesUpAfterFiveTriesWithUserdelsWords(t *testing.T) {
	w := newAccountWorld(t)
	if _, err := w.a.Ensure(w.record); err != nil {
		t.Fatal(err)
	}
	w.userdel = 99
	err := w.a.Remove("abox")
	if err == nil || err.Error() != "could not remove service account abox: userdel: user abox is currently used by process 4242" || len(w.slept) != 5 {
		t.Fatalf("%v %v", err, w.slept)
	}
	w.passwd["abox"] = "abox:x:1001:1001:edited:/home/abox:/usr/sbin/nologin"
	if err := w.a.Remove("abox"); err == nil || !strings.Contains(err.Error(), "missing the abox-service-account marker") {
		t.Fatalf("%v", err)
	}
}

type pickCase struct{ name, passwd, manifestAccount string }

func pickCases() []pickCase {
	return []pickCase{
		{"empty", "", ""},
		{"abox taken", "abox:x:1001:1001:somebody:/home/abox:/bin/bash\n", ""},
		{"abox and abox-2 taken", "abox:x:1001:1001:x:/h:/bin/sh\nabox-2:x:1002:1002:y:/h:/bin/sh\n", ""},
		{"recorded with marker", "abox-7:x:1007:1007:abox-service-account:/home/abox-7:/bin/sh\n", "abox-7"},
		{"recorded without marker", "abox-7:x:1007:1007:other:/home/abox-7:/bin/sh\n", "abox-7"},
	}
}

func pickWorld(t *testing.T, c pickCase) *accountWorld {
	t.Helper()
	w := newAccountWorld(t)
	w.passwd = map[string]string{}
	for _, row := range strings.Split(strings.TrimSpace(c.passwd), "\n") {
		if row != "" {
			w.passwd[strings.Split(row, ":")[0]] = row
		}
	}
	if c.manifestAccount != "" {
		acct := testAccount(t, c.manifestAccount, "1007", c.manifestAccount, "/home/x", w.p.Marker)
		recordIn(t, w.record, func(in *box.Instance) { in.Account = acct })
	}
	etc := filepath.Join(w.p.Root, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etc, "passwd"), []byte(c.passwd), 0o644); err != nil {
		t.Fatal(err)
	}
	var groups strings.Builder
	for _, row := range strings.Split(strings.TrimSpace(c.passwd), "\n") {
		if f := strings.Split(row, ":"); len(f) > 3 {
			groups.WriteString(f[0] + ":x:" + f[3] + ":\n")
		}
	}
	if err := os.WriteFile(filepath.Join(etc, "group"), []byte(groups.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return w
}

// Pick's answer per case is testdata/golden/account-pick.json (-update rewrites it).
func TestPickIsItsGolden(t *testing.T) {
	got := map[string]string{}
	for _, c := range pickCases() {
		got[c.name] = pickWorld(t, c).a.Pick()
	}
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	clitest.Golden(t, "account-pick.json", string(data)+"\n")
}

// Refused before the manifest records it: uninstall trusts the recorded home as a root it may remove.
func TestEnsureRecordsNothingItWouldRefuse(t *testing.T) {
	w := newAccountWorld(t)
	acct := testAccount(t, "abox", "1001", "abox", "/home/abox", w.p.Marker)
	recordIn(t, w.record, func(in *box.Instance) { in.Account = acct })
	w.passwd["abox"] = "abox:x:1001:1001:abox-service-account:/:/usr/sbin/nologin"
	w.groups["1001"] = "abox"
	if _, err := w.a.Ensure(w.record); err == nil || !strings.Contains(err.Error(), "not a clean absolute path") {
		t.Fatalf("%v", err)
	}
	if m := w.manifest(); !strings.Contains(m, `"home": "/home/abox"`) || strings.Contains(m, "account-home") {
		t.Errorf("the refused account was recorded:\n%s", m)
	}
}
