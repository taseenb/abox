package life

import (
	"strings"
	"testing"
)

func webWorld(t *testing.T) (*accountWorld, *WebAccount, []ServiceAccount) {
	t.Helper()
	w := newAccountWorld(t)
	svc, err := w.a.Ensure(w.record)
	if err != nil {
		t.Fatal(err)
	}
	agents, err := NewAgentsAccount(w.a).EnsureAgents(w.record)
	if err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	return w, NewWebAccount(w.a), []ServiceAccount{svc, agents}
}

// A system account with no home and no login and its own group, recorded as .web_account; a second ensure adopts it.
func TestEnsureWebMakesASystemAccountAndRecordsIt(t *testing.T) {
	w, web, others := webWorld(t)
	acct, err := web.EnsureWeb(w.record, others...)
	if err != nil {
		t.Fatal(err)
	}
	if acct != (ServiceAccount{Name: "abox-web", UID: "999", Group: "abox-web", Home: "/nonexistent"}) {
		t.Fatalf("%+v", acct)
	}
	if !w.run.Called("useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --user-group --comment abox-web-account abox-web") {
		t.Errorf("calls: %v", w.run.Calls())
	}
	if w.run.Called("loginctl enable-linger abox-web") {
		t.Error("linger for the web account: it has no user manager")
	}
	if want := "\n== creating the web account abox-web\n   web account abox-web (uid 999), no home, no password, nologin\n"; w.out.String() != want {
		t.Errorf("out %q", w.out.String())
	}
	m := w.manifest()
	for _, s := range []string{`"web_account": {`, `"name": "abox-web"`, `"uid": 999`, `"home": "/nonexistent"`, `"marker": "abox-web-account"`} {
		if !strings.Contains(m, s) {
			t.Errorf("no %s in\n%s", s, m)
		}
	}
	if strings.Contains(m, "/nonexistent\",\n      \"kind\"") || strings.Contains(m, `"kind": "web-account-home"`) {
		t.Error("the web account's home is recorded as a path abox made")
	}
	w.out.Reset()
	again, err := web.EnsureWeb(w.record, others...)
	if err != nil || again != acct || w.out.String() != "   reusing abox web account abox-web\n" {
		t.Errorf("%+v %v %q", again, err, w.out.String())
	}
}

func TestEnsureWebNeverAdoptsAnUnmarkedAccount(t *testing.T) {
	for _, gecos := range []string{"somebody else", "abox-service-account", "abox-agent-account"} {
		w, web, others := webWorld(t)
		w.passwd["abox-web"] = "abox-web:x:1500:1500:" + gecos + ":/nonexistent:/usr/sbin/nologin"
		w.groups["1500"] = "abox-web"
		_, err := web.EnsureWeb(w.record, others...)
		if err == nil || err.Error() != "account abox-web exists but is not an abox web account, so abox will not use it" {
			t.Errorf("%s: %v", gecos, err)
		}
		if !strings.Contains(w.passwd["abox-web"], gecos) || strings.Contains(w.manifest(), "web_account") || w.run.Called("useradd --system") {
			t.Errorf("%s: the account was changed, made or recorded", gecos)
		}
	}
}

// A marked web account that shares a uid or a group with the service account or the agents' is refused: the group
// read and the admin socket belong to the web account alone.
func TestEnsureWebRefusesASharedUIDOrGroup(t *testing.T) {
	for name, row := range map[string]string{
		"the service account's uid":   "abox-web:x:1001:1500:abox-web-account:/nonexistent:/usr/sbin/nologin",
		"the agents' group":           "abox-web:x:1500:1002:abox-web-account:/nonexistent:/usr/sbin/nologin",
		"the service account's group": "abox-web:x:1500:1001:abox-web-account:/nonexistent:/usr/sbin/nologin",
	} {
		w, web, others := webWorld(t)
		w.passwd["abox-web"] = row
		w.groups["1500"] = "abox-web"
		_, err := web.EnsureWeb(w.record, others...)
		if err == nil || err.Error() != "the web account abox-web shares a uid or a group with abox or abox-agent, so abox will not use it" {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(w.manifest(), "web_account") {
			t.Errorf("%s: recorded", name)
		}
	}
}

func TestRemoveWebRemovesOnlyTheRecordedOne(t *testing.T) {
	w, web, others := webWorld(t)
	if err := web.RemoveWeb("abox-web"); err == nil || !strings.Contains(err.Error(), "does not record it as the web account") {
		t.Fatalf("not recorded yet: %v", err)
	}
	if _, err := web.EnsureWeb(w.record, others...); err != nil {
		t.Fatal(err)
	}
	if err := web.RemoveWeb("abox-agent"); err == nil || !strings.Contains(err.Error(), "does not record it as the web account") {
		t.Fatalf("the agents' account through the web remover: %v", err)
	}
	w.out.Reset()
	if err := web.RemoveWeb("abox-web"); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.passwd["abox-web"]; ok || !w.run.Called("userdel abox-web") || w.out.String() != "   removed web account abox-web\n" {
		t.Errorf("%q %v", w.out.String(), w.run.Calls())
	}
	for _, name := range []string{"abox", "abox-agent"} {
		if _, ok := w.passwd[name]; !ok {
			t.Errorf("%s went with it", name)
		}
	}
	if err := web.RemoveWeb("abox-web"); err != nil {
		t.Error(err)
	}
}
