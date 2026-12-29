package contracttest

import (
	"path/filepath"
	"testing"
)

// The fake answers only the chassis's read routes; anything else (a credential above all) is refused.
func TestTheFakeRepoHostServesTheReadRoutesAlone(t *testing.T) {
	fake := &RepoHostFake{Repos: []FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true}},
		Access: map[string]FakeAccess{"o/ci": {Push: FakeVerdict{OK: true}, Paths: &FakeVerdict{Why: "No."}}}}
	sock := filepath.Join(ShortDir(t), "f.sock")
	Serve(t, sock, fake)
	client := Client(sock)
	for _, route := range [][2]string{{"GET", "/health"}, {"GET", "/repos"}, {"GET", "/repo?slug=o%2Fr"},
		{"GET", "/repo/files?slug=o%2Fr&names=package.json"}, {"GET", "/checks?repos=o%2Fr&managed=o%2Fr"}} {
		if status, body := get(t, client, route[0], "http://repo-host"+route[1], ""); status != 200 {
			t.Errorf("%s %s: %d %s", route[0], route[1], status, body)
		}
	}
	if _, body := get(t, client, "GET", "http://repo-host/health", ""); body != `{"auth":"token","author":{"email":"abox-test-bot@users.noreply.forge.example","name":"abox-test-bot"},"login":"abox-test-bot","status":"ok","unavailable":{}}` {
		t.Errorf("the zero health: %s", body)
	}
	// paths (revision 3) is answered only when asked: Push's verdict unless given
	for target, want := range map[string]string{
		"slug=o%2Fr":                 `{"credential":"The box's token","kind":"classic","login":"abox-test-bot","push":{"ok":true}}`,
		"slug=o%2Fr&paths=a&paths=b": `{"credential":"The box's token","kind":"classic","login":"abox-test-bot","paths":{"ok":true},"push":{"ok":true}}`,
		"slug=o%2Fci&paths=a":        `{"credential":"The box's token","kind":"classic","login":"abox-test-bot","paths":{"ok":false,"why":"No."},"push":{"ok":true}}`,
	} {
		if _, body := get(t, client, "GET", "http://repo-host/repo/access?"+target, ""); body != want {
			t.Errorf("access %s: %s", target, body)
		}
	}
	for _, c := range []struct{ method, target, want string }{
		{"POST", "/repo", `{"error":"POST /repo is not an operation of repo-host@1 this fake serves","kind":"refused"}`},
		{"POST", "/repo/credential", `{"error":"slug is required","kind":"refused"}`},
		{"GET", "/changes", `{"error":"slug is required","kind":"refused"}`},
		{"GET", "/repo", `{"error":"slug is required","kind":"refused"}`},
		{"GET", "/repo/files?slug=o%2Fnone", `{"error":"repository o/none not found","kind":"refused"}`},
	} {
		status, body := get(t, client, c.method, "http://repo-host"+c.target, "")
		if status < 400 || body != c.want {
			t.Errorf("%s %s: %d %s", c.method, c.target, status, body)
		}
	}
}
