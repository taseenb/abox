package gateway

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
)

func pktLines(lines ...string) []byte {
	var b bytes.Buffer
	for _, l := range lines {
		if l == "" {
			b.WriteString("0000")
			continue
		}
		pkt(&b, []byte(l))
	}
	return b.Bytes()
}

const zero = "0000000000000000000000000000000000000000"

// A gzip push asking side-band-64k and push options is refused in sideband 1, and the upstream gets nothing.
func TestARefusedPushIsReportedInItsBand(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	body := pktLines(zero+" "+strings.Repeat("1", 40)+" refs/heads/main\x00report-status side-band-64k push-options agent=git/2\n",
		zero+" "+strings.Repeat("2", 40)+" refs/heads/abox/x\n", "", "an option\n", "")
	body = append(body, "PACK-not-read"...)
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write(body)
	_ = zw.Close()
	req, _ := http.NewRequest("POST", r.gw.URL+"/"+testSlug+".git/git-receive-pack", &z)
	req.SetBasicAuth(testUser, testSecret)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	inner := pktLines("unpack ok\n", "ng refs/heads/main "+whyDefault+"\n", "ng refs/heads/abox/x "+whyRest+"\n", "")
	want := pktLines("\x02abox: main is the default branch of acme/web, so the gateway refuses this push.\n",
		"\x02abox: run abox push --pr -m \"TITLE\" in this folder. It moves the work to a new branch, pushes it and opens a draft pull request.\n",
		"\x01"+string(inner), "")
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/x-git-receive-pack-result" || !bytes.Equal(got, want) {
		t.Fatalf("%d %s\n%q\nwant %q", res.StatusCode, res.Header.Get("Content-Type"), got, want)
	}
	if r.upPushes.Load() != 0 || len(r.host.CredentialAsks()) != 0 {
		t.Fatalf("a refused push reached the upstream (%d) or asked a credential (%v)", r.upPushes.Load(), r.host.CredentialAsks())
	}
}

func TestReadCommands(t *testing.T) {
	cmds, caps, err := readCommands(bytes.NewReader(pktLines("shallow "+zero+"\n", zero+" "+zero+" refs/heads/a\x00report-status\n", "")))
	if err != nil || len(cmds) != 1 || cmds[0].ref != "refs/heads/a" || len(caps) != 1 {
		t.Fatalf("%v %v %v", cmds, caps, err)
	}
	for _, bad := range [][]byte{pktLines("push-cert\x00report-status\n", ""), []byte("00"), pktLines(zero+" x refs/heads/a\n", ""), []byte("zzzz")} {
		if _, _, err := readCommands(bytes.NewReader(bad)); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
	if report(nil, nil, 1000, nil)[4] != 1 {
		t.Fatal("side-band's report is not in band 1")
	}
}

func TestLoadReadsTheUnit(t *testing.T) {
	dir := t.TempDir()
	files := sys.OSFS{NoSync: true}
	p := box.Paths{Root: dir, LogDir: dir, ConfigDeployed: filepath.Join(dir, "config.json")}
	if err := os.MkdirAll(filepath.Dir(box.GatewayAuditFile(p)), 0o755); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if _, err := Load(files, p, getenv, io.Discard); err == nil || !strings.Contains(err.Error(), box.GatewayUnit) {
		t.Fatalf("no account: %v", err)
	}
	env[box.GatewayDevUserEnv], env[box.GatewayDevUIDEnv] = "abox-dev", "1001"
	if _, err := Load(files, p, getenv, io.Discard); err == nil || !strings.Contains(err.Error(), "CREDENTIALS_DIRECTORY") {
		t.Fatalf("no credentials: %v", err)
	}
	env["CREDENTIALS_DIRECTORY"] = dir
	if _, err := Load(files, p, getenv, io.Discard); err == nil || !strings.Contains(err.Error(), box.GatewaySecretCredential) {
		t.Fatalf("no secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, box.GatewaySecretCredential), []byte(testSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigDeployed, []byte(`{"schema_version": 1, "repos": [{"slug": "acme/web"}, {"slug": "acme/api"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(files, p, getenv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	repos, err := cfg.Repos()
	if cfg.DevUser != "abox-dev" || cfg.DevUID != 1001 || !cfg.Secret.Matches([]byte(testSecret)) || err != nil || strings.Join(repos, " ") != "acme/web acme/api" {
		t.Fatalf("%s %d %v %v", cfg.DevUser, cfg.DevUID, repos, err)
	}
	if _, err := cfg.Audit.Write([]byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(box.GatewayAuditFile(p)); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("the audit file: %v %v", fi, err)
	}
	if box.GatewayURL("acme/web") != "http://127.0.0.1:49383/acme/web.git" {
		t.Fatal(box.GatewayURL("acme/web"))
	}
}

func TestRefusalReadsTheDefaultBranchInAnyCase(t *testing.T) {
	for ref, want := range map[string]string{
		"refs/heads/main": whyDefault, "refs/heads/Main": whyDefault, "refs/heads/MAIN": whyDefault,
		"refs/heads/main-2": "", "refs/tags/v1": whyTag, "refs/notes/x": whyBranch, "refs/heads/": whyBranch,
	} {
		if got := refusal(command{ref: ref}, "main"); got != want {
			t.Errorf("%s: %q, want %q", ref, got, want)
		}
	}
}

// postPush posts body to the test repository's receive-pack in encoding ("": none) and answers the status and body.
func postPush(t *testing.T, r *rig, body []byte, encoding string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", r.gw.URL+"/"+testSlug+".git/git-receive-pack", bytes.NewReader(body))
	req.SetBasicAuth(testUser, testSecret)
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	return res.StatusCode, got
}

// A NUL after the ref on a later command line ends the ref there, as git's receive-pack reads it: the default branch
// behind it is refused, and the upstream gets nothing.
func TestALaterLinesNULDoesNotHideTheDefaultBranch(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	body := pktLines(zero+" "+strings.Repeat("1", 40)+" refs/heads/abox/x\x00report-status\n",
		strings.Repeat("3", 40)+" "+strings.Repeat("2", 40)+" refs/heads/main\x00x\n", "")
	body = append(body, "PACK-not-read"...)
	status, got := postPush(t, r, body, "")
	want := pktLines("unpack ok\n", "ng refs/heads/abox/x "+whyRest+"\n", "ng refs/heads/main "+whyDefault+"\n", "")
	if status != http.StatusOK || !bytes.Equal(got, want) {
		t.Fatalf("%d\n%q\nwant %q", status, got, want)
	}
	if r.upPushes.Load() != 0 {
		t.Fatal("the push reached the upstream")
	}
}

// A NUL on a later line naming a feature branch only ends its ref; the capabilities come from the first line.
func TestALaterLinesNULEndsItsRef(t *testing.T) {
	cmds, caps, err := readCommands(bytes.NewReader(pktLines(zero+" "+zero+" refs/heads/abox/x\x00report-status\n",
		zero+" "+zero+" refs/heads/abox/y\x00side-band-64k\n", "")))
	if err != nil || len(cmds) != 2 || cmds[1].ref != "refs/heads/abox/y" || strings.Join(caps, " ") != "report-status" {
		t.Fatalf("%q %v %v", cmds, caps, err)
	}
	for _, c := range cmds {
		if why := refusal(c, "main"); why != "" {
			t.Fatalf("%s: %s", c.ref, why)
		}
	}
}

// A branch whose name git check-ref-format refuses is refused, before the default branch is read.
func TestARefNameGitRefusesIsRefused(t *testing.T) {
	for _, ref := range []string{"refs/heads/a\x01b", "refs/heads/main\x7f", "refs/heads/a\tb", "refs/heads/a b",
		"refs/heads/a..b", "refs/heads/main/", "refs/heads//main", "refs/heads/.main", "refs/heads/main.lock",
		"refs/heads/main.", "refs/heads/a@{1}", "refs/heads/a~1", "refs/heads/a^", "refs/heads/a:b", "refs/heads/a?",
		"refs/heads/a*", "refs/heads/a[", "refs/heads/a\\b", "refs/heads/main\x00"} {
		if got := refusal(command{ref: ref}, "main"); got != whyName {
			t.Errorf("%q: %q, want %q", ref, got, whyName)
		}
	}
	for _, ref := range []string{"refs/heads/abox/x", "refs/heads/a.b", "refs/heads/a@b", "refs/heads/é"} {
		if got := refusal(command{ref: ref}, "main"); got != "" {
			t.Errorf("%q: %q", ref, got)
		}
	}
}

// A push in another Content-Encoding than gzip is refused with 415 before anything is read; x-gzip is decoded.
func TestAPushInAnotherEncodingIsRefused(t *testing.T) {
	r := newRig(t, contracttest.FakePassword, "")
	body := pktLines(zero+" "+strings.Repeat("1", 40)+" refs/heads/main\x00report-status\n", "")
	for _, enc := range []string{"deflate", "br", "identity", "gzip, deflate"} {
		if status, got := postPush(t, r, body, enc); status != http.StatusUnsupportedMediaType || !strings.Contains(string(got), whyEncoding) {
			t.Errorf("%s: %d %q", enc, status, got)
		}
	}
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write(body)
	_ = zw.Close()
	want := pktLines("unpack ok\n", "ng refs/heads/main "+whyDefault+"\n", "")
	if status, got := postPush(t, r, z.Bytes(), "x-gzip"); status != http.StatusOK || !bytes.Equal(got, want) {
		t.Errorf("x-gzip: %d %q", status, got)
	}
	if r.upPushes.Load() != 0 || strings.Count(r.audit.String(), whyEncoding) != 4 {
		t.Fatalf("upstream %d, the audit: %s", r.upPushes.Load(), r.audit.String())
	}
	if _, ok := pushEncoding([]string{"gzip", "deflate"}); ok {
		t.Fatal("two encodings were taken")
	}
}
