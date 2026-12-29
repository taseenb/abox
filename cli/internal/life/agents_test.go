package life

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestEnsureAgentsMakesTheAgentsAccountBesideTheService(t *testing.T) {
	w := newAccountWorld(t)
	if _, err := w.a.Ensure(w.record); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	agents := NewAgentsAccount(w.a)
	acct, err := agents.EnsureAgents(w.record)
	if err != nil {
		t.Fatal(err)
	}
	home := w.p.Root + "/home/abox-agent"
	if acct != (ServiceAccount{Name: "abox-agent", UID: "1002", Group: "abox-agent", Home: home}) {
		t.Fatalf("%+v", acct)
	}
	if !w.run.Called("useradd --create-home --home-dir " + home + " --shell /usr/sbin/nologin --user-group --comment abox-agent-account abox-agent") {
		t.Errorf("calls: %v", w.run.Calls())
	}
	if w.run.Called("loginctl enable-linger abox-agent") {
		t.Error("linger at creation: the installer turns it on last")
	}
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o750 {
		t.Errorf("home: %v %v", info, err)
	}
	if want := "\n== creating the agents' account abox-agent\n   agents' account abox-agent (uid 1002), home " + home + ", no password, nologin\n"; w.out.String() != want {
		t.Errorf("out %q", w.out.String())
	}
	m := w.manifest()
	for _, s := range []string{`"agent_account": {`, `"name": "abox-agent"`, `"uid": 1002`, `"marker": "abox-agent-account"`,
		`"kind": "agent-account-home"`, `"marker": "abox-service-account"`} {
		if !strings.Contains(m, s) {
			t.Errorf("no %s in\n%s", s, m)
		}
	}
	w.out.Reset()
	again, err := agents.EnsureAgents(w.record)
	if err != nil || again != acct || w.out.String() != "   reusing abox agents' account abox-agent\n" {
		t.Errorf("%+v %v %q", again, err, w.out.String())
	}
}

func TestEnsureAgentsNeverAdoptsAnUnmarkedAccount(t *testing.T) {
	for _, gecos := range []string{"somebody else", "abox-service-account"} {
		w := newAccountWorld(t)
		if _, err := w.a.Ensure(w.record); err != nil {
			t.Fatal(err)
		}
		w.passwd["abox-agent"] = "abox-agent:x:1500:1500:" + gecos + ":/home/abox-agent:/bin/bash"
		_, err := NewAgentsAccount(w.a).EnsureAgents(w.record)
		if err == nil || err.Error() != "account abox-agent exists but is not an abox agents' account, so abox will not use it" {
			t.Errorf("%s: %v", gecos, err)
		}
		if !strings.Contains(w.passwd["abox-agent"], gecos) || strings.Contains(w.manifest(), "agent_account") {
			t.Errorf("%s: the account was changed or recorded", gecos)
		}
	}
}

func TestRemoveAgentsRemovesOnlyTheRecordedOne(t *testing.T) {
	w := newAccountWorld(t)
	if _, err := w.a.Ensure(w.record); err != nil {
		t.Fatal(err)
	}
	agents := NewAgentsAccount(w.a)
	if err := agents.RemoveAgents("abox-agent"); err == nil || !strings.Contains(err.Error(), "does not record it as the agents' account") {
		t.Fatalf("not recorded yet: %v", err)
	}
	if _, err := agents.EnsureAgents(w.record); err != nil {
		t.Fatal(err)
	}
	if err := agents.RemoveAgents("abox"); err == nil || !strings.Contains(err.Error(), "does not record it as the agents' account") {
		t.Fatalf("the service account through the agents' remover: %v", err)
	}
	w.out.Reset()
	if err := agents.RemoveAgents("abox-agent"); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.passwd["abox-agent"]; ok || !w.run.Called("loginctl disable-linger abox-agent") ||
		!w.run.Called("systemctl stop user@1002.service") || w.out.String() != "   removed agents' account abox-agent\n" {
		t.Errorf("%q %v", w.out.String(), w.run.Calls())
	}
	if _, ok := w.passwd["abox"]; !ok {
		t.Error("the service account went with it")
	}
}

func writeAll(t *testing.T, files map[string]string) {
	t.Helper()
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUninstallRemovesBothAccountsOrKeepsBoth(t *testing.T) {
	for _, keep := range []bool{false, true} {
		u, p, run := runWorld(t, "", func(run *systest.FakeRunner, p box.Paths) {
			run.On("getent", "passwd", "abox").Prints("abox:x:1001:1001:abox-service-account:" + p.Home + ":/usr/sbin/nologin\n")
			run.On("getent", "passwd", "abox-agent").Prints("abox-agent:x:1002:1002:abox-agent-account:" + p.Root + "/home/abox-agent:/usr/sbin/nologin\n")
			run.On("getent", "passwd", "abox-web").Prints("abox-web:x:999:999:abox-web-account:/nonexistent:/usr/sbin/nologin\n")
			run.On("id", "-u", "abox").Prints("1001\n")
			run.On("id", "-u", "abox-agent").Prints("1002\n")
			run.On("userdel")
			run.On("loginctl")
			run.On("systemctl", "is-active").Exits(3)
			run.On("systemctl")
		})
		raw, err := os.ReadFile(p.Instance)
		if err != nil {
			t.Fatal(err)
		}
		accounts := `,"account":{"name":"abox","uid":1001,"group":"abox","home":"` + p.Home + `","marker":"abox-service-account"}` +
			`,"agent_account":{"name":"abox-agent","uid":1002,"group":"abox-agent","home":"` + p.Root + `/home/abox-agent","marker":"abox-agent-account"}` +
			`,"web_account":{"name":"abox-web","uid":999,"group":"abox-web","home":"/nonexistent","marker":"abox-web-account"}}`
		if err := os.WriteFile(p.Instance, append(raw[:len(raw)-1], accounts...), 0o644); err != nil {
			t.Fatal(err)
		}
		webState := box.WebStateDir(p)
		if err := os.MkdirAll(filepath.Join(webState, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		u.Opt = UninstallOptions{Yes: true, KeepAccount: keep}
		if err := u.Run(); err != nil {
			t.Fatal(err)
		}
		var dels []string
		for _, c := range run.Calls() {
			if strings.HasPrefix(c, "userdel ") {
				dels = append(dels, c)
			}
		}
		want := "userdel abox-web|userdel --remove abox-agent|userdel --remove abox"
		if keep {
			want = ""
		}
		if got := strings.Join(dels, "|"); got != want {
			t.Errorf("keep=%v: %q", keep, got)
		}
		if _, err := os.Stat(webState); !os.IsNotExist(err) {
			t.Errorf("keep=%v: the web server's directory stays: %v", keep, err)
		}
	}
}

// VersionBefore compares x.y.z releases, a pre-release with its release; anything else is never before.
func TestVersionBefore(t *testing.T) {
	for v, want := range map[string]bool{"1.5.11": true, "1.5.10": true, "1.4.0": true, "1.5.12": false, "1.5.12-dev": false,
		"1.5.13": false, "1.6.0": false, "2.0.0": false, "": false, "garbage": false, "0.5": false} {
		if got := VersionBefore(v, 1, 5, 12); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}
