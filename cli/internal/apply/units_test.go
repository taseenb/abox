package apply

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	replays "github.com/taseenb/abox/cli/internal/golden"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The test worlds' uids: the service account's and the agents'.
const (
	testServiceUID = "1001"
	testAgentUID   = "1002"
)

func golden(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(repo(t), "cli", "testdata", "golden", "box-apply")
	text, err := replays.Read(dir, strings.TrimSuffix(name, ".txt"))
	if err != nil {
		t.Fatal(err)
	}
	clitest.Seen(t, filepath.Join(dir, name))
	return text
}

func section(snap, name string) string {
	_, rest, ok := strings.Cut(snap, "## "+name+"\n")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i+1]
	}
	return rest
}

// withExtension sets extensions.id to opts (JSON object text); recorded worlds hold extensions.github, so no test may
// assume an empty object.
func withExtension(t *testing.T, config, id, opts string) string {
	t.Helper()
	doc, err := box.ParseDoc([]byte(config))
	root, ok := doc.(*box.Object)
	if err != nil || !ok {
		t.Fatalf("the configuration is not a JSON object: %v", err)
	}
	exts, ok := box.FieldOf(root, "extensions").(*box.Object)
	if !ok {
		exts = box.NewObject()
	}
	v, err := box.ParseDoc([]byte(opts))
	if err != nil {
		t.Fatal(err)
	}
	exts.Set(id, v)
	root.Set("extensions", exts)
	return string(box.Format(doc))
}

type world struct {
	root string
	b    *Box
	out  bytes.Buffer
	err  bytes.Buffer
	env  map[string]string
}

func newWorld(t *testing.T, deployed string, creds ...string) *world {
	t.Helper()
	w := &world{root: t.TempDir()}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(w.root, "etc", "abox", "config.json"), strings.ReplaceAll(deployed, "<ROOT>", w.root), 0o644)
	write(filepath.Join(w.root, "etc", "abox", "instance.json"), `{"schema":"abox/instance@1","schema_version":1}`+"\n", 0o644)
	for _, c := range creds {
		write(filepath.Join(w.root, "etc", "credstore.encrypted", box.CredentialFile(c)), "sealed\n", 0o600)
	}
	if err := os.MkdirAll(filepath.Join(w.root, "etc", "systemd", "system"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.env = map[string]string{"ABOX_ROOT": w.root, "ABOX_TEST": "1", "OPENCODE_BIN_PATH": filepath.Join(repo(t), "tests", "stubs", "opencode"),
		"ABOX_SRC": repo(t), "TMPDIR": t.TempDir(), "ABOX_UID_NUM": testServiceUID, "ABOX_AGENT_UID_NUM": testAgentUID}
	getenv := func(k string) string { return w.env[k] }
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := sys.Session{Out: &w.out, Err: &w.err, Getenv: getenv, FS: sys.OSFS{NoSync: true}, Runner: systest.RenderCache{Runner: sys.OSRunner{}}, Net: &systest.FakeNet{}}
	w.b = New(context.Background(), s, p, false)
	if err := os.MkdirAll(p.Bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// the sandbox has no account database: a host with a real abox-agent must not leak its home
	w.b.LookupAccount = func(string) (box.Account, bool) { return box.Account{}, false }
	// the agents' home, where a harness's write places abox's own MCP server
	if err := os.MkdirAll(w.b.Agents().Home, 0o750); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) norm(s string) string { return strings.ReplaceAll(s, w.root, "<ROOT>") }

func TestEveryTemplateRendersAsItsGolden(t *testing.T) {
	templates, err := filepath.Glob(filepath.Join(repo(t), "systemd", "*"))
	if err != nil || len(templates) == 0 {
		t.Fatalf("templates: %v %v", templates, err)
	}
	templates = slices.DeleteFunc(templates, func(p string) bool { return filepath.Base(p) == "abox.tmpfiles" })
	update := os.Getenv("ABOX_GOLDEN_UPDATE") == "1"
	root := filepath.Join(repo(t), "cli", "testdata", "golden", "box-apply")
	// units2 holds only the units that differ on a box without a provider
	for _, c := range []struct {
		dir, snap string
		creds     []string
		sub       string
	}{
		{"units", "apply/snap-unchanged.txt", []string{"github_token", "provider_deepseek", "opencode_server_password", "hindsight_db_password"}, ""},
		{"units2", "apply2/snap-unchanged.txt", []string{"github_token", "opencode_server_password", "hindsight_db_password"}, "two"},
	} {
		deployed := section(golden(t, c.snap), "config.json")
		if c.sub != "" {
			deployed = strings.ReplaceAll(deployed, "<ROOT>/"+c.sub, "<ROOT>")
		}
		w := newWorld(t, deployed, c.creds...)
		w.env[box.DevUIDEnv] = "1003"
		// the release's catalog, so the units of no harness show the wall they render on a box (HarnessWall)
		if err := os.MkdirAll(w.b.P.Tree, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(repo(t), "extensions"), CatalogDir(w.b.P.Tree)); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, c.dir)
		if update {
			_ = os.RemoveAll(dir)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, tmpl := range templates {
			name := filepath.Base(tmpl)
			got, err := w.b.RenderUnit(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			g := w.norm(string(got))
			recording := c.dir + "/" + name + ".txt"
			if c.dir == "units2" {
				if same := golden(t, "units/"+name+".txt") == g; same && update {
					continue
				} else if _, err := os.Stat(filepath.Join(root, recording)); err != nil && !update {
					recording = "units/" + name + ".txt"
				}
			}
			if update {
				if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(g), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if want := golden(t, recording); g != want {
				t.Errorf("%s/%s (ABOX_GOLDEN_UPDATE=1 writes it):\n%s", c.dir, name, lineDiff(want, g))
			}
		}
		if !update && c.dir == "units" {
			if have, _ := filepath.Glob(filepath.Join(dir, "*.txt")); len(have) != len(templates) {
				t.Errorf("%s: %d goldens for %d templates (ABOX_GOLDEN_UPDATE=1 writes them)", c.dir, len(have), len(templates))
			}
		}
	}
}

func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var out []string
	for i := 0; i < len(w) || i < len(g); i++ {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			out = append(out, "  want: "+a, "  got:  "+b)
			if len(out) > 8 {
				break
			}
		}
	}
	return strings.Join(out, "\n")
}

func TestInstallUnitRecordsItOnce(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "provider_deepseek")
	fake := &systest.FakeRunner{}
	fake.On("systemctl")
	w.b.S.Runner = fake
	for i := 0; i < 2; i++ {
		if err := w.b.InstallServiceUnits(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.b.InstallUnit("abox-web.service", "copy.service"); err != nil {
		t.Fatal(err)
	}
	manifest, _ := os.ReadFile(w.b.P.Instance)
	doc, _ := box.ParseDoc(manifest)
	units := string(box.FormatCompact(box.FieldOf(doc, "units")))
	if units != `["abox-admin.socket","abox-admin@.service","abox-agentd.service","abox-agentd.socket","abox-backup.service","abox-backup.timer","abox-control.socket","abox-restart-owed.path","abox-restart-owed.service","abox-web.service","abox-web.socket","abox-workspace.socket","abox-workspace@.service","copy.service","system-aboxext.slice"]`+"\n" {
		t.Errorf("units %s", units)
	}
	info, err := os.Stat(filepath.Join(w.b.P.Systemd, "abox-web.service"))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", info, err)
	}
	w.b.P.Systemd = filepath.Join(w.root, "nowhere")
	if err := w.b.InstallWebUnit(); err == nil || err.Error() != "the parent folder of "+filepath.Join(w.root, "nowhere", "abox-web.service")+" is missing. Apply the manifest first" {
		t.Errorf("%v", err)
	}
	if err := w.b.InstallUnit("nope.service", ""); err == nil || !strings.Contains(err.Error(), "the unit template ") {
		t.Errorf("%v", err)
	}
}

func TestTheBackupTimerFollowsTheConfiguration(t *testing.T) {
	for _, c := range []struct{ config, want string }{
		{`{}`, "systemctl daemon-reload; systemctl enable --now abox-backup.timer"},
		{`{"backup":{"scheduled":true}}`, "systemctl daemon-reload; systemctl enable --now abox-backup.timer"},
		{`{"backup":{"scheduled":false}}`, "systemctl daemon-reload; systemctl disable --now abox-backup.timer"},
	} {
		w := newWorld(t, c.config+"\n")
		f := &systest.FakeRunner{}
		f.On("systemctl")
		w.b.S.Runner = f
		if err := w.b.ConvergeBackupTimer(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.Calls(), "; "); got != c.want {
			t.Errorf("%s: %s", c.config, got)
		}
		manifest, _ := os.ReadFile(w.b.P.Instance)
		doc, _ := box.ParseDoc(manifest)
		if units := string(box.FormatCompact(box.FieldOf(doc, "units"))); units != `["abox-backup.service","abox-backup.timer"]`+"\n" {
			t.Errorf("%s", units)
		}
	}
}

func TestWaitForServer(t *testing.T) {
	w := newWorld(t, "{}\n")
	if !w.b.WaitForServer(-1) {
		t.Error("the sandbox waits for nothing")
	}
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	slept := 0
	sleep = func(time.Duration) { slept++ }
	defer func() { sleep = time.Sleep }()
	net := w.b.S.Net.(*systest.FakeNet)
	if w.b.WaitForServer(3) || slept != 3 {
		t.Errorf("a free port is not a server: slept %d", slept)
	}
	net.FreeErr = errors.New("in use")
	if !w.b.WaitForServer(3) {
		t.Error("a listening port is the server")
	}
}

func TestWaitForServerZeroGivesUpAtOnce(t *testing.T) {
	w := newWorld(t, "{}\n")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	slept := 0
	sleep = func(time.Duration) { slept++ }
	defer func() { sleep = time.Sleep }()
	if w.b.WaitForServer(0) || slept != 0 {
		t.Errorf("0 waited %d", slept)
	}
	w.env["ABOX_SERVER_READY_TIMEOUT"] = "0"
	if w.b.WaitForServer(-1) || slept != 0 {
		t.Errorf("ABOX_SERVER_READY_TIMEOUT=0 waited %d", slept)
	}
	delete(w.env, "ABOX_SERVER_READY_TIMEOUT")
	if w.b.WaitForServer(-1) || slept != 30 {
		t.Errorf("the default waited %d", slept)
	}
}

// agentd holds no GitHub credential: its unit loads none, names no GitHub App socket, and is in the groups of trigger@1's and
// repo-host@1's sockets.
func TestAgentdsUnitHoldsNoGitHubCredential(t *testing.T) {
	agentd := filepath.Join(repo(t), "systemd", "abox-agentd.service")
	for _, auth := range []string{"app", "token"} {
		deployed := strings.Replace(section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "{", `{"extensions": {"github": {"auth": "`+auth+`"}},`, 1)
		w := newWorld(t, deployed, "github_token", "github_app_key", "opencode_server_password")
		got, err := w.b.RenderUnit(agentd)
		if err != nil {
			t.Fatalf("%s: %v", auth, err)
		}
		text := string(got)
		for _, banned := range []string{"github_token", "github_app_key", "ABOX_GITHUB_APP_SOCKET", "/run/abox-github-app/", "github-app", "__ABOX_"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s: agentd's unit holds %q:\n%s", auth, banned, text)
			}
		}
		if !strings.Contains(text, "\nSupplementaryGroups=abox-trigger-1 abox-repo-host-1 abox-agent-harness-1\n") {
			t.Errorf("%s: agentd is not in the providers' groups:\n%s", auth, text)
		}
	}
}

// Workspace helper units: socket 0600 for the service account; instances run as the agents' account, no credential,
// the agents' uid in the runtime directory (never %U).
func TestTheWorkspaceHelpersUnitsRender(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	socket, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.WorkspaceSocketUnit))
	if err != nil {
		t.Fatal(err)
	}
	service, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.WorkspaceServiceUnit))
	if err != nil {
		t.Fatal(err)
	}
	agents := w.b.Agents()
	for _, want := range []string{"ListenStream=" + box.WorkspaceSocket + "\n", "SocketUser=" + w.b.P.User + "\n",
		"SocketGroup=" + w.b.P.Group + "\n", "SocketMode=0600\n", "Accept=yes\n"} {
		if !strings.Contains(string(socket), want) {
			t.Errorf("the socket has no %q:\n%s", want, socket)
		}
	}
	for _, want := range []string{"User=abox-agent\n", "Group=abox-agent\n", "ExecStart=" + w.b.P.Tree + "/bin/workspace-helper\n",
		"StandardInput=socket\n", "StandardOutput=socket\n", "Environment=HOME=" + agents.Home + "\n",
		"Environment=ABOX_WORKSPACE_ROOT=" + agents.Home + "/workspace\n", "Environment=XDG_RUNTIME_DIR=/run/user/" + testAgentUID + "\n",
		"ReadWritePaths=" + agents.Home + "\n",
		// every agents' unit sees the store read-only at ~/.agents/skills
		"BindReadOnlyPaths=-" + box.SkillsStore(w.b.P) + ":" + agents.Home + "/.agents/skills\n", "InaccessiblePaths=-" + w.b.P.Home + "\n", "NoNewPrivileges=yes\n", "PrivateTmp=yes\n"} {
		if !strings.Contains(string(service), want) {
			t.Errorf("the service has no %q:\n%s", want, service)
		}
	}
	for _, text := range []string{string(socket), string(service)} {
		if strings.Contains(text, "__ABOX_") || strings.Contains(text, "%U") {
			t.Errorf("a placeholder or %%U left:\n%s", text)
		}
	}
	if strings.Contains(string(service), "LoadCredential") || strings.Contains(string(service), "SetCredential") ||
		strings.Contains(string(service), "\nUser="+w.b.P.User+"\n") {
		t.Errorf("the helper holds a credential or runs as the service account:\n%s", service)
	}
}

// Admin helper units: socket root's and the web group's (0660); one instance per connection, `abox admin serve` as root.
func TestTheAdminHelpersUnitsRender(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	socket, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.AdminSocketUnit))
	if err != nil {
		t.Fatal(err)
	}
	service, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.AdminServiceUnit))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ListenStream=" + box.AdminSocket + "\n", "SocketUser=root\n", "SocketGroup=" + w.b.Web().Group + "\n",
		"SocketMode=0660\n", "Accept=yes\n", "MaxConnections=8\n", "WantedBy=sockets.target\n"} {
		if !strings.Contains(string(socket), want) {
			t.Errorf("the socket has no %q:\n%s", want, socket)
		}
	}
	if w.b.Web().Group != "abox-web" {
		t.Errorf("the web account's group %q", w.b.Web().Group)
	}
	for _, want := range []string{"ExecStart=" + w.b.P.Tree + "/bin/abox admin serve\n", "SyslogIdentifier=admin-helper\n", "StandardInput=socket\n",
		"StandardOutput=socket\n", "StandardError=journal\n", "UMask=0077\n",
		"NoNewPrivileges=yes\n", "PrivateTmp=yes\n", "RuntimeMaxSec=1800\n", "MemoryMax=" + box.AdminMemoryMax + "\n"} {
		if !strings.Contains(string(service), want) {
			t.Errorf("the service has no %q:\n%s", want, service)
		}
	}
	for _, text := range []string{string(socket), string(service)} {
		if strings.Contains(text, "__ABOX_") || strings.Contains(text, "%U") {
			t.Errorf("a placeholder or %%U left:\n%s", text)
		}
	}
	if strings.Contains(string(service), "\nUser=") || strings.Contains(string(service), "Credential") {
		t.Errorf("the helper names an account or holds a credential:\n%s", service)
	}
}

func TestInstallServiceUnitsBringsTheAdminHelper(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	fake := &systest.FakeRunner{}
	fake.On("systemctl")
	w.b.S.Runner = fake
	if err := w.b.InstallServiceUnits(); err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{box.AdminSocketUnit, box.AdminServiceUnit} {
		if info, err := os.Stat(filepath.Join(w.b.P.Systemd, unit)); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("%s not installed 0644: %v %v", unit, info, err)
		}
	}
	calls := strings.Join(fake.Calls(), "\n")
	if !strings.Contains(calls, "systemctl daemon-reload\nsystemctl enable --now "+box.AdminSocketUnit) {
		t.Errorf("the socket was not started after a reload: %q", calls)
	}
	w2 := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	fails := &systest.FakeRunner{}
	fails.On("systemctl", "enable", "--now", box.AdminSocketUnit).Exits(1)
	fails.On("systemctl", "daemon-reload")
	w2.b.S.Runner = fails
	if err := w2.b.InstallAdminHelper(); err != nil {
		t.Fatal(err)
	}
	if want := "could not start " + box.AdminSocketUnit + ". Run sudo abox doctor"; !strings.Contains(w2.err.String(), want) {
		t.Errorf("no warning %q: %q", want, w2.err.String())
	}
	w3 := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	reload := &systest.FakeRunner{}
	reload.On("systemctl", "daemon-reload").Complains("Failed to reload daemon: Access denied\n").Exits(1)
	w3.b.S.Runner = reload
	if err := w3.b.InstallAdminHelper(); err == nil || err.Error() != "systemctl daemon-reload: Failed to reload daemon: Access denied" {
		t.Errorf("a failed daemon-reload: %v", err)
	}
	if calls := reload.Calls(); slices.Contains(calls, "systemctl enable --now "+box.AdminSocketUnit) {
		t.Errorf("the socket started after a failed reload: %q", calls)
	}
}

// The web port is the socket's: systemd holds 127.0.0.1:PORT and keeps listening until the socket restarts.
func TestInstallWebUnitHoldsThePortInASocket(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token", "provider_deepseek")
	fake := &systest.FakeRunner{}
	fake.On("systemctl")
	w.b.S.Runner = fake
	if err := w.b.InstallWebUnit(); err != nil {
		t.Fatal(err)
	}
	socket, err := os.ReadFile(filepath.Join(w.b.P.Systemd, box.WebSocketUnit))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"ListenStream=127.0.0.1:49381", "Service=abox-web.service", "Accept=no", "IPAddressDeny=any",
		"IPAddressAllow=127.0.0.0/8 ::1", "WantedBy=sockets.target"} {
		if !slices.Contains(strings.Split(string(socket), "\n"), line) {
			t.Errorf("the socket has no line %q:\n%s", line, socket)
		}
	}
	service, _ := os.ReadFile(filepath.Join(w.b.P.Systemd, box.WebUnit))
	for _, line := range []string{"Requires=abox-web.socket", "StandardInput=socket", "StandardOutput=journal", "Environment=ABOX_WEB_LISTEN=stdin",
		"Also=abox-web.socket"} {
		if !slices.Contains(strings.Split(string(service), "\n"), line) {
			t.Errorf("the service has no line %q", line)
		}
	}
	manifest, _ := os.ReadFile(w.b.P.Instance)
	doc, _ := box.ParseDoc(manifest)
	if units := string(box.FormatCompact(box.FieldOf(doc, "units"))); !strings.Contains(units, `"abox-web.service","abox-web.socket"`) {
		t.Errorf("units %s", units)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("a new socket was restarted: %q", calls)
	}
	if err := w.b.InstallWebUnit(); err != nil || len(fake.Calls()) != 0 {
		t.Errorf("%v %q", err, fake.Calls())
	}
	w.b.P.WebPort = 49399
	if err := w.b.InstallWebUnit(); err != nil {
		t.Fatal(err)
	}
	if calls := strings.Join(fake.Calls(), "\n"); calls != "systemctl daemon-reload\nsystemctl try-restart "+box.WebSocketUnit {
		t.Errorf("calls %q", calls)
	}
	if socket, _ := os.ReadFile(filepath.Join(w.b.P.Systemd, box.WebSocketUnit)); !strings.Contains(string(socket), "\nListenStream=127.0.0.1:49399\n") {
		t.Errorf("%s", socket)
	}
}

// A uid that is not known is refused outside the test sandbox: /run/user/ is no runtime directory.
func TestAUnitNeedsTheAccountsUid(t *testing.T) {
	w := newWorld(t, section(golden(t, "apply/snap-unchanged.txt"), "config.json"), "github_token")
	delete(w.env, "ABOX_TEST")
	delete(w.env, "ABOX_AGENT_UID_NUM")
	w.b.forgetAgents()
	if _, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", box.WorkspaceServiceUnit)); err == nil ||
		!strings.Contains(err.Error(), "the agents' account abox-agent has no uid") {
		t.Errorf("%v", err)
	}
}

func TestInstallAgentUnitsBringsTheWorkspaceHelperInBothModes(t *testing.T) {
	deployed := section(golden(t, "apply/snap-unchanged.txt"), "config.json")
	for _, app := range []bool{false, true} {
		w := newWorld(t, deployed, "github_token", "github_app_key", "opencode_server_password")
		if err := os.MkdirAll(w.b.P.Bin, 0o755); err != nil {
			t.Fatal(err)
		}
		fake := &systest.FakeRunner{}
		fake.On("systemctl")
		w.b.S.Runner = fake
		if app {
			if err := os.WriteFile(w.b.P.ConfigDeployed, []byte(strings.Replace(deployed, "{", `{"extensions": {"github": {"auth": "app"}},`, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.b.InstallAgentUnits(); err != nil {
			t.Fatal(err)
		}
		for _, unit := range []string{box.WorkspaceSocketUnit, box.WorkspaceServiceUnit} {
			if _, err := os.Stat(filepath.Join(w.b.P.Systemd, unit)); err != nil {
				t.Errorf("app=%v: %s not installed: %v", app, unit, err)
			}
		}
		if calls := strings.Join(fake.Calls(), "\n"); !strings.Contains(calls, "systemctl enable --now "+box.WorkspaceSocketUnit) {
			t.Errorf("app=%v: the socket was not started: %q", app, calls)
		}
		manifest, _ := os.ReadFile(w.b.P.Instance)
		for _, unit := range []string{box.WorkspaceSocketUnit, box.WorkspaceServiceUnit} {
			if !strings.Contains(string(manifest), unit) {
				t.Errorf("app=%v: %s not recorded: %s", app, unit, manifest)
			}
		}
	}
}

func TestTheAgentsUnitsCarryTheExtensionsPathAndVariables(t *testing.T) {
	deployed := section(golden(t, "apply/snap-unchanged.txt"), "config.json")
	w := newWorld(t, deployed, "github_token", "provider_deepseek", "opencode_server_password")
	record := `{"schema": "abox/instance@1", "extensions": {"docker": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "sha256:x", "status": "installed",
		"journal": [{"n": 1, "kind": "agents", "key": "agents", "data": {"env": {"DOCKER_HOST": "unix:///run/user/1002/docker.sock"}}, "undo": "remove", "gen": 1}]},
		"mise": {"v": 3, "origin": "abox", "version": "1.0.0", "options_hash": "sha256:y", "status": "installed",
		"journal": [{"n": 2, "kind": "agents", "key": "agents", "data": {"path": ["/opt/abox/tools/mise/1"], "env": {"MISE_X": "1"}}, "undo": "remove", "gen": 1}]}}}`
	if err := os.WriteFile(w.b.P.Instance, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"abox-workspace@.service"} {
		got, err := w.b.RenderUnit(filepath.Join(repo(t), "systemd", name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(got)
		if !strings.Contains(text, "\nEnvironment=PATH=/opt/abox/tools/mise/1:") ||
			!strings.Contains(text, "\nEnvironment=\"DOCKER_HOST=unix:///run/user/1002/docker.sock\"\nEnvironment=\"MISE_X=1\"\n") ||
			strings.Contains(text, "__ABOX_") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

func reloads(calls []string) int {
	n := 0
	for _, c := range calls {
		if c == "systemctl daemon-reload" {
			n++
		}
	}
	return n
}

// systemd is reloaded only after a unit file changed, but a Box's first reload always runs (a run that died between a
// write and its reload left systemd behind).
func TestASecondConvergeReloadsSystemdOnce(t *testing.T) {
	w := newWorld(t, "{}\n")
	f := &systest.FakeRunner{}
	f.On("systemctl")
	w.b.S.Runner = f
	if err := w.b.InstallWorkspaceHelper(); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeBackupTimer(); err != nil {
		t.Fatal(err)
	}
	first := reloads(f.Calls())
	b := New(context.Background(), w.b.S, w.b.P, false)
	fresh := &systest.FakeRunner{}
	fresh.On("systemctl")
	b.S.Runner = fresh
	for _, step := range []func() error{b.InstallWorkspaceHelper, b.ConvergeBackupTimer, b.ConvergeBackupTimer} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if n := reloads(fresh.Calls()); n != 1 {
		t.Errorf("unchanged units, one Box: %d reloads, want 1: %q", n, fresh.Calls())
	}
	if first != 2 {
		t.Errorf("new units: %d reloads, want 2 (one per write): %q", first, f.Calls())
	}
	if calls := fresh.Calls(); !slices.Contains(calls, "systemctl enable --now "+box.WorkspaceSocketUnit) || !slices.Contains(calls, "systemctl enable --now "+box.BackupTimerUnit) {
		t.Errorf("the units were not enabled: %q", calls)
	}
}

func TestAChangedUnitReloadsSystemd(t *testing.T) {
	w := newWorld(t, "{}\n")
	f := &systest.FakeRunner{}
	f.On("systemctl")
	w.b.S.Runner = f
	if err := w.b.ConvergeBackupTimer(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.b.P.Systemd, box.BackupTimerUnit), []byte("[Timer]\nOnCalendar=hourly\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeBackupTimer(); err != nil {
		t.Fatal(err)
	}
	if n := reloads(f.Calls()); n != 2 {
		t.Errorf("a changed unit between two converges: %d reloads, want 2: %q", n, f.Calls())
	}
	fails := &systest.FakeRunner{}
	fails.On("systemctl", "daemon-reload").Exits(1)
	w.b.S.Runner = fails
	if err := os.WriteFile(filepath.Join(w.b.P.Systemd, box.BackupTimerUnit), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ConvergeBackupTimer(); err == nil {
		t.Fatal("a failed daemon-reload did not fail the converge")
	}
	again := &systest.FakeRunner{}
	again.On("systemctl")
	w.b.S.Runner = again
	if err := w.b.ConvergeBackupTimer(); err != nil {
		t.Fatal(err)
	}
	if n := reloads(again.Calls()); n != 1 {
		t.Errorf("after a failed reload: %d reloads, want 1: %q", n, again.Calls())
	}
}

func enables(calls []string) map[string]int {
	n := map[string]int{}
	for _, c := range calls {
		if rest, ok := strings.CutPrefix(c, "systemctl enable "); ok {
			f := strings.Fields(rest)
			n[f[len(f)-1]]++
		}
	}
	return n
}

// A Box enables a unit once, unless it rewrote the file with other bytes (or disabled it); a new Box enables again.
func TestABoxEnablesAUnitOnce(t *testing.T) {
	w := newWorld(t, "{}\n")
	f := &systest.FakeRunner{}
	f.On("systemctl")
	w.b.S.Runner = f
	converge := func(b *Box) {
		t.Helper()
		if err := b.InstallServiceUnits(); err != nil {
			t.Fatal(err)
		}
		b.Ensure("abox-agentd.service")
	}
	converge(w.b)
	converge(w.b)
	for unit, n := range enables(f.Calls()) {
		if n != 1 {
			t.Errorf("two converges on one Box: %s enabled %d times, want 1: %q", unit, n, f.Calls())
		}
	}
	if n := enables(f.Calls())[box.WorkspaceSocketUnit]; n != 1 {
		t.Fatalf("the workspace socket was enabled %d times, want 1: %q", n, f.Calls())
	}
	changed := &systest.FakeRunner{}
	changed.On("systemctl")
	w.b.S.Runner = changed
	if err := os.WriteFile(filepath.Join(w.b.P.Systemd, box.BackupTimerUnit), []byte("[Timer]\nOnCalendar=hourly\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	converge(w.b)
	if got := enables(changed.Calls()); got[box.BackupTimerUnit] != 1 || len(got) != 1 {
		t.Errorf("a rewritten unit: enables %v, want %s once", got, box.BackupTimerUnit)
	}
	fresh := &systest.FakeRunner{}
	fresh.On("systemctl")
	b := New(context.Background(), w.b.S, w.b.P, false)
	b.LookupAccount = w.b.LookupAccount
	b.S.Runner = fresh
	converge(b)
	if got := enables(fresh.Calls()); got[box.WorkspaceSocketUnit] != 1 || got["abox-agentd.service"] != 1 {
		t.Errorf("a new Box: enables %v, want each unit once", got)
	}
}

// A unit the Box disabled is enabled again when asked.
func TestABoxEnablesAUnitItDisabled(t *testing.T) {
	w := newWorld(t, "{}\n")
	f := &systest.FakeRunner{}
	f.On("systemctl")
	w.b.S.Runner = f
	if err := w.b.Enable(box.BackupTimerUnit, true); err != nil {
		t.Fatal(err)
	}
	w.b.Disable(box.BackupTimerUnit)
	if err := w.b.Enable(box.BackupTimerUnit, true); err != nil {
		t.Fatal(err)
	}
	if n := enables(f.Calls())[box.BackupTimerUnit]; n != 2 {
		t.Errorf("enable, disable, enable: %d enables, want 2: %q", n, f.Calls())
	}
}

// The Box's streamed commands each name a bound: a command given a writer gets no default one.
func TestTheBoxsStreamedCommandsAreBounded(t *testing.T) {
	w := newWorld(t, "{}\n")
	f := &systest.FakeRunner{}
	f.On("docker")
	w.b.S.Runner = f
	w.b.docker("image", "inspect", "x")
	seen := 0
	for _, c := range f.Recorded() {
		if filepath.Base(c.Cmd.Name) == "docker" {
			seen++
			if c.Cmd.Timeout != sys.TimeoutTool {
				t.Errorf("%s: bound %v, want %v", c.Cmd.Describe(), c.Cmd.Timeout, sys.TimeoutTool)
			}
		}
	}
	if seen != 1 {
		t.Errorf("docker did not run: %q", f.Calls())
	}
}

// A server exiting at every start is not waited out: the wait stops at once and says why, with the journal's last line.
func TestWaitForServerStopsAtACrashLoop(t *testing.T) {
	w := newWorld(t, `{"extensions": {"opencode": {}}}`+"\n")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	slept := 0
	sleep = func(time.Duration) { slept++ }
	defer func() { sleep = time.Sleep }()
	run := &systest.FakeRunner{}
	run.On("systemctl", "show", serverUnit, "-p", "NRestarts", "--value").Prints("3\n")
	run.On("journalctl", "-u", serverUnit).Prints("CREDENTIALS_DIRECTORY is not set\n")
	w.b.S.Runner = run
	ok, why := w.b.WaitForServerWhy(30)
	if ok || slept != 0 || why != "it exits at every start (3 restarts): CREDENTIALS_DIRECTORY is not set" {
		t.Errorf("ok=%v slept %d why %q", ok, slept, why)
	}
}
