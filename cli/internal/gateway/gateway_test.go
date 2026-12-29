package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// call sends one request to the gateway with the user and password given ("" user: no Authorization).
func (r *rig) call(method, path, user, pass, body string) (int, string, http.Header) {
	r.t.Helper()
	req, err := http.NewRequest(method, r.gw.URL+path, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data), res.Header
}

const refsPath = "/" + testSlug + ".git/info/refs?service=git-upload-pack"

func TestTheCallerMustBeThePersonsAccount(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	r.uid.Store(1002)
	status, body, _ := r.call("GET", refsPath, testUser, testSecret, "")
	if status != http.StatusForbidden || !strings.Contains(body, "only the person's account may use the gateway") {
		t.Fatalf("another uid: %d %q", status, body)
	}
	if _, err := r.try(r.dir, "ls-remote", r.url(testSlug)); err == nil {
		t.Fatal("git reached the repository from another uid")
	}
	if len(r.host.CredentialAsks()) != 0 {
		t.Fatalf("a credential was asked for another uid: %v", r.host.CredentialAsks())
	}
}

func TestTheSecretIsAsked(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	status, _, h := r.call("GET", refsPath, "", "", "")
	if status != http.StatusUnauthorized || h.Get("WWW-Authenticate") != `Basic realm="abox"` {
		t.Fatalf("no secret: %d %v", status, h)
	}
	for _, who := range [][2]string{{testUser, "wrong"}, {"abox-agent", testSecret}, {testUser, ""}} {
		if status, _, _ := r.call("GET", refsPath, who[0], who[1], ""); status != http.StatusForbidden {
			t.Errorf("%s with a wrong secret: %d", who[0], status)
		}
	}
	if len(r.host.CredentialAsks()) != 0 {
		t.Fatalf("a credential was asked without the secret: %v", r.host.CredentialAsks())
	}
}

func TestOnlyConfiguredRepositoriesAndGitRoutes(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	status, body, _ := r.call("GET", "/other/repo.git/info/refs?service=git-upload-pack", testUser, testSecret, "")
	if status != http.StatusNotFound || !strings.Contains(body, "other/repo") {
		t.Fatalf("an unconfigured repository: %d %q", status, body)
	}
	if out, err := r.try(r.dir, "ls-remote", r.url("other/repo")); err == nil {
		t.Fatalf("git reached an unconfigured repository: %s", out)
	}
	for _, path := range []string{"/" + testSlug + ".git/HEAD", "/" + testSlug + ".git/objects/info/packs",
		"/" + testSlug + ".git/info/refs?service=git-upload-archive", "/", "/abox/other"} {
		if status, _, _ := r.call("GET", path, testUser, testSecret, ""); status != http.StatusNotFound && status != http.StatusForbidden {
			t.Errorf("GET %s: %d", path, status)
		}
	}
}

func TestCloneFetchAndAFeatureBranch(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	dir := r.clone("work")
	r.git(dir, "fetch", "-q", "origin")
	r.git(dir, "switch", "-q", "-c", "abox/feature")
	r.commit(dir, "feature.txt")
	out := r.git(dir, "push", "-u", "origin", "HEAD")
	local := strings.TrimSpace(r.git(dir, "rev-parse", "HEAD"))
	if got := r.upRef("refs/heads/abox/feature"); got != local {
		t.Fatalf("the upstream's abox/feature is %q, not %q\n%s", got, local, out)
	}
	r.git(dir, "push", "-q", "origin", "--delete", "abox/feature")
	if got := r.upRef("refs/heads/abox/feature"); got != "" {
		t.Fatalf("the feature branch was not deleted: %s", got)
	}
	uses := map[string]bool{}
	for _, a := range r.host.CredentialAsks() {
		uses[a.Use] = true
		if a.Slug != testSlug || a.Renew {
			t.Errorf("credential asked: %+v", a)
		}
	}
	if !uses["fetch"] || !uses["push"] {
		t.Errorf("credential uses: %v", uses)
	}
	audit := r.audit.String()
	if !strings.Contains(audit, `"op":"push"`) || !strings.Contains(audit, `"outcome":"sent"`) || !strings.Contains(audit, "refs/heads/abox/feature") {
		t.Errorf("the audit: %s", audit)
	}
	r.noLeak(contracttest.FakePassword)
}

// refused pushes the refspecs and checks git shows each reason, the upstream got nothing and its refs are unchanged.
func (r *rig) refused(dir string, refspecs []string, reasons ...string) {
	r.t.Helper()
	mainBefore := r.upRef("refs/heads/main")
	pushes := r.upPushes.Load()
	out, err := r.try(dir, append([]string{"push", "origin"}, refspecs...)...)
	if err == nil {
		r.t.Fatalf("git push %v went through:\n%s", refspecs, out)
	}
	for _, why := range reasons {
		if !strings.Contains(out, why) {
			r.t.Errorf("git push %v does not show %q:\n%s", refspecs, why, out)
		}
	}
	if r.upPushes.Load() != pushes {
		r.t.Errorf("git push %v reached the upstream", refspecs)
	}
	if got := r.upRef("refs/heads/main"); got != mainBefore {
		r.t.Errorf("the upstream's main moved to %s", got)
	}
}

func TestTheDefaultBranchAndTagsAreRefusedWhole(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	dir := r.clone("work")
	r.commit(dir, "on-main.txt")
	r.refused(dir, []string{"main"}, "[remote rejected] main -> main ("+whyDefault+")",
		"remote: abox: main is the default branch of acme/web, so the gateway refuses this push.",
		"remote: abox: run abox push --pr -m \"TITLE\" in this folder. It moves the work to a new branch, pushes it and opens a draft pull request.")
	r.git(dir, "tag", "v1")
	r.refused(dir, []string{"v1"}, whyTag, "remote: abox: the gateway pushes no tags. Make the tag on Forge, with a release.")
	r.git(dir, "branch", "abox/side")
	r.refused(dir, []string{"main", "abox/side"}, whyDefault, "abox/side -> abox/side ("+whyRest+")")
	if got := r.upRef("refs/heads/abox/side"); got != "" {
		t.Fatalf("the feature branch of a refused push reached the upstream: %s", got)
	}
	r.refused(dir, []string{"HEAD:refs/notes/x"}, whyBranch)
	audit := r.audit.String()
	if strings.Count(audit, `"outcome":"refused"`) != 4 || !strings.Contains(audit, whyTag) {
		t.Errorf("the audit: %s", audit)
	}
	r.noLeak(contracttest.FakePassword)
}

func TestTheCredentialIsRenewedOnce(t *testing.T) {
	r := newRig(t, "stale-host-token-42", "fresh-host-token-43")
	dir := r.clone("work")
	r.git(dir, "fetch", "-q", "origin")
	renewed := 0
	for _, a := range r.host.CredentialAsks() {
		if a.Renew {
			renewed++
		}
	}
	if renewed == 0 {
		t.Fatalf("no credential was renewed: %v", r.host.CredentialAsks())
	}
	r.noLeak("stale-host-token-42", "fresh-host-token-43")
}

// TestTheRemotesRefusalIsNotHandedToTheCaller: a remote that refuses even the renewed credential is the gateway's 502
// with the host's hint; its 401 and its challenge never reach the person's git (which would ask for a credential).
func TestTheRemotesRefusalIsNotHandedToTheCaller(t *testing.T) {
	r := newRig(t, "host-token-51", "host-token-52")
	r.upToken.Store("a-token-no-one-holds")
	status, body, h := r.call("GET", refsPath, testUser, testSecret, "")
	if status != http.StatusBadGateway || h.Get("WWW-Authenticate") != "" || body != credentialLine+"\n" {
		t.Fatalf("the remote's refusal reached the caller: %d %q %v", status, body, h)
	}
	// git shows the line of a failed info/refs (text/plain) as remote:
	if out, err := r.try(r.dir, "ls-remote", r.url(testSlug)); err == nil || !strings.Contains(out, "remote: "+credentialLine+"\n") {
		t.Fatalf("git ls-remote: %v\n%s", err, out)
	}
	// the host's own credential refused (its kind auth): the same line
	r.host.Errors = map[string]contracttest.FakeError{"/repo/credential": {Kind: "auth", Error: "the App's key was refused"}}
	if status, body, _ := r.call("GET", refsPath, testUser, testSecret, ""); status != http.StatusBadGateway || body != credentialLine+"\n" {
		t.Fatalf("the host's credential refused: %d %q", status, body)
	}
	r.noLeak("host-token-51", "host-token-52")
}

const credentialLine = "abox: Forge refused the box's credential. From your computer, run abox doctor to see why."

func TestTheDraftEndpoint(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	in, _ := json.Marshal(DraftRequest{Slug: testSlug, Head: "abox/feature", Title: "A change", Body: "Why"})
	status, body, _ := r.call("POST", "/abox/draft", testUser, testSecret, string(in))
	var got DraftAnswer
	if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || got.URL == "" {
		t.Fatalf("draft: %d %q", status, body)
	}
	changes := r.host.Changes()
	if len(changes) != 1 || changes[0].Base != "main" || changes[0].Head != "abox/feature" || changes[0].URL != got.URL || got.Existing {
		t.Fatalf("changes: %+v, answer %+v", changes, got)
	}
	// the same head again: the open one, no second POST /changes
	status, body, _ = r.call("POST", "/abox/draft", testUser, testSecret, string(in))
	var again DraftAnswer
	if status != http.StatusOK || json.Unmarshal([]byte(body), &again) != nil || again.URL != got.URL || !again.Existing {
		t.Fatalf("draft again: %d %q", status, body)
	}
	if !strings.Contains(body, `"existing":true`) || len(r.host.Changes()) != 1 {
		t.Fatalf("a second draft opened: %q %+v", body, r.host.Changes())
	}
	for _, bad := range []DraftRequest{{Slug: testSlug, Head: "main", Title: "x"}, {Slug: testSlug, Head: "Main", Title: "x"}, {Slug: testSlug, Head: "-x", Title: "x"},
		{Slug: testSlug, Head: "a..b", Title: "x"}, {Slug: testSlug, Head: "abox/x", Title: " "}, {Slug: "other/repo", Head: "abox/x", Title: "x"}} {
		in, _ := json.Marshal(bad)
		if status, body, _ := r.call("POST", "/abox/draft", testUser, testSecret, string(in)); status < 400 || status > 499 || body == "" {
			t.Errorf("draft %+v: %d %q", bad, status, body)
		}
	}
	if len(r.host.Changes()) != 1 {
		t.Fatalf("a refused draft reached the host: %+v", r.host.Changes())
	}
	r.uid.Store(1002)
	if status, _, _ := r.call("POST", "/abox/draft", testUser, testSecret, string(in)); status != http.StatusForbidden {
		t.Fatalf("a draft from another uid: %d", status)
	}
	audit := r.audit.String()
	if !strings.Contains(audit, `"op":"draft"`) || !strings.Contains(audit, `"outcome":"opened"`) || !strings.Contains(audit, `"outcome":"existing"`) ||
		!strings.Contains(audit, whyDefault) {
		t.Errorf("the audit: %s", audit)
	}
	r.noLeak(contracttest.FakePassword)
}

// The gateway never starts on an empty secret: a credential that holds only a newline is refused by Load, before the
// configuration is read.
func TestLoadRefusesAnEmptySecret(t *testing.T) {
	cred := t.TempDir()
	env := map[string]string{box.GatewayDevUserEnv: "abox-dev", box.GatewayDevUIDEnv: "1001", "CREDENTIALS_DIRECTORY": cred}
	if err := os.WriteFile(filepath.Join(cred, box.GatewaySecretCredential), []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(sys.OSFS{NoSync: true}, box.Paths{}, func(k string) string { return env[k] }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "credential is empty") {
		t.Fatalf("an empty secret: %v", err)
	}
}
