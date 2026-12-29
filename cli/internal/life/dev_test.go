package life

import (
	"os"
	"strings"
	"testing"
)

// devWorld: the service and agents' accounts made, as the installer has them before the person's.
func devWorld(t *testing.T) (*accountWorld, *DevAccount, []ServiceAccount) {
	t.Helper()
	w := newAccountWorld(t)
	sa, err := w.a.Ensure(w.record)
	if err != nil {
		t.Fatal(err)
	}
	aa, err := NewAgentsAccount(w.a).EnsureAgents(w.record)
	if err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	return w, NewDevAccount(w.a), []ServiceAccount{sa, aa}
}

func TestEnsureDevMakesThePersonsAccount(t *testing.T) {
	w, dev, others := devWorld(t)
	acct, err := dev.EnsureDev(w.record, others...)
	if err != nil {
		t.Fatal(err)
	}
	home := w.p.Root + "/home/abox-dev"
	if acct != (ServiceAccount{Name: "abox-dev", UID: "1003", Group: "abox-dev", Home: home}) {
		t.Fatalf("%+v", acct)
	}
	if !w.run.Called("useradd --create-home --home-dir " + home + " --shell /usr/sbin/nologin --user-group --comment abox-dev-account abox-dev") {
		t.Errorf("calls: %v", w.run.Calls())
	}
	for _, c := range []string{"loginctl enable-linger abox-dev", "usermod --add-subuids"} {
		if w.run.Called(c) {
			t.Errorf("%s: the person's account has no linger and no subids", c)
		}
	}
	for _, dir := range []string{home, home + "/work"} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o750 {
			t.Errorf("%s: %v %v", dir, info, err)
		}
	}
	if want := "\n== creating the person's account abox-dev\n   person's account abox-dev (uid 1003), home " + home + ", no password, nologin\n"; w.out.String() != want {
		t.Errorf("out %q", w.out.String())
	}
	m := w.manifest()
	for _, s := range []string{`"dev_account": {`, `"name": "abox-dev"`, `"uid": 1003`, `"marker": "abox-dev-account"`, `"kind": "dev-account-home"`} {
		if !strings.Contains(m, s) {
			t.Errorf("no %s in\n%s", s, m)
		}
	}
	w.out.Reset()
	again, err := dev.EnsureDev(w.record, others...)
	if err != nil || again != acct || w.out.String() != "   reusing abox person's account abox-dev\n" {
		t.Errorf("%+v %v %q", again, err, w.out.String())
	}
}

func TestEnsureDevAdoptsOnlyItsMarker(t *testing.T) {
	w, dev, others := devWorld(t)
	w.passwd["abox-dev"] = "abox-dev:x:1003:1003:abox-dev-account:" + w.p.Root + "/home/abox-dev:/usr/sbin/nologin"
	w.groups["1003"] = "abox-dev"
	if _, err := dev.EnsureDev(w.record, others...); err != nil || w.run.Called("useradd --create-home --home-dir "+w.p.Root+"/home/abox-dev") {
		t.Fatalf("adopt: %v", err)
	}

	for _, gecos := range []string{"somebody else", "abox-agent-account", "abox-service-account"} {
		w, dev, others := devWorld(t)
		w.passwd["abox-dev"] = "abox-dev:x:1500:1500:" + gecos + ":/home/abox-dev:/bin/bash"
		_, err := dev.EnsureDev(w.record, others...)
		if err == nil || err.Error() != "account abox-dev exists but is not an abox person's account, so abox will not use it" {
			t.Errorf("%s: %v", gecos, err)
		}
		if !strings.Contains(w.passwd["abox-dev"], gecos) || strings.Contains(w.manifest(), "dev_account") {
			t.Errorf("%s: the account was changed or recorded", gecos)
		}
	}
}

func TestEnsureDevRefusesASharedGroupOrHome(t *testing.T) {
	for name, line := range map[string]func(w *accountWorld) string{
		"the agents' group": func(w *accountWorld) string {
			return "abox-dev:x:1003:1002:abox-dev-account:" + w.p.Root + "/home/abox-dev:/usr/sbin/nologin"
		},
		"the service's home": func(w *accountWorld) string {
			return "abox-dev:x:1003:1003:abox-dev-account:" + w.p.Root + "/home/abox:/usr/sbin/nologin"
		},
		"the agents' home": func(w *accountWorld) string {
			return "abox-dev:x:1003:1003:abox-dev-account:" + w.p.Root + "/home/abox-agent:/usr/sbin/nologin"
		},
	} {
		w, dev, others := devWorld(t)
		w.passwd["abox-dev"] = line(w)
		w.groups["1003"] = "abox-dev"
		_, err := dev.EnsureDev(w.record, others...)
		if err == nil || !strings.Contains(err.Error(), "shares a uid, group or home with") {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(w.manifest(), "dev_account") {
			t.Errorf("%s: recorded", name)
		}
	}
}

func TestRemoveDevRemovesOnlyTheRecordedOne(t *testing.T) {
	w, dev, others := devWorld(t)
	if err := dev.RemoveDev("abox-dev"); err == nil || !strings.Contains(err.Error(), "does not record it as the person's account") {
		t.Fatalf("not recorded yet: %v", err)
	}
	if _, err := dev.EnsureDev(w.record, others...); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"abox", "abox-agent"} {
		if err := dev.RemoveDev(name); err == nil || !strings.Contains(err.Error(), "does not record it as the person's account") {
			t.Fatalf("%s through the person's remover: %v", name, err)
		}
	}
	w.passwd["abox-dev"] = strings.Replace(w.passwd["abox-dev"], "abox-dev-account", "someone", 1)
	if err := dev.RemoveDev("abox-dev"); err == nil || !strings.Contains(err.Error(), "missing the abox-dev-account marker") {
		t.Fatalf("unmarked: %v", err)
	}
	w.passwd["abox-dev"] = strings.Replace(w.passwd["abox-dev"], "someone", "abox-dev-account", 1)
	w.out.Reset()
	if err := dev.RemoveDev("abox-dev"); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.passwd["abox-dev"]; ok || !w.run.Called("userdel --remove abox-dev") || w.out.String() != "   removed person's account abox-dev\n" {
		t.Errorf("%q %v", w.out.String(), w.run.Calls())
	}
	for _, name := range []string{"abox", "abox-agent"} {
		if _, ok := w.passwd[name]; !ok {
			t.Errorf("%s went with it", name)
		}
	}
}
