package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testkey"
)

// The value is sealed on systemd-creds' standard input and nowhere else.

// sweep lists the fixtures' secret values, which no answer, audit line or record may hold.
func sweep(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "secret-sweep.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Values [][]string `json:"values"`
	}
	if err := json.Unmarshal(data, &list); err != nil || len(list.Values) == 0 {
		t.Fatalf("the sweep list: %v", err)
	}
	var values []string
	for _, parts := range list.Values {
		values = append(values, strings.Join(parts, ""))
	}
	return values
}

var (
	fixtureToken = testkey.Of("classic", "S1fixtureToken0123456789abc")
	fixtureKey   = testkey.Of("openai", "S1fixtureKey012345")
)

// Each fixture value is also listed without its prefix (a text that dropped it still holds the secret).
func TestTheSweepListHoldsEveryFixtureValue(t *testing.T) {
	t.Parallel()
	list := sweep(t)
	for _, v := range []string{fixtureToken, fixtureKey, fixtureValue, strings.TrimPrefix(fixtureToken, "ghp_"),
		strings.TrimPrefix(fixtureKey, "sk-"), strings.TrimPrefix(fixtureValue, "sk_live_")} {
		if !slices.Contains(list, v) {
			t.Errorf("the sweep list (cli/testdata/secret-sweep.json) has no %q", v)
		}
	}
}

type credWorld struct {
	t       *testing.T
	root    string
	env     map[string]string
	h       *clitest.Harness
	d       Deps
	secrets []string
}

func newCredWorld(t *testing.T) *credWorld { t.Helper(); return newCredWorldWith(t, nil, nil) }

func newCredWorldWith(t *testing.T, vars map[string]string, first func(r *systest.FakeRunner)) *credWorld {
	t.Helper()
	root := clitest.MakeBox(t, t.TempDir())
	clitest.WithHarness(t, root, "opencode")
	env := map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}
	for k, v := range vars {
		env[k] = v
	}
	h := clitest.New(env)
	r := h.Runner
	r.On("systemctl", "--version").Prints("systemd 255 (255.4-1ubuntu8)\n") // the sandbox's probe: no PrivatePIDs=
	if first != nil {
		first(r)
	}
	r.On("systemd-creds", "has-tpm2").Exits(1)
	r.On("systemd-creds", "encrypt").Responds(func(c sys.Cmd) sys.Result {
		_ = os.WriteFile(c.Args[len(c.Args)-1], []byte("sealed\n"), 0o600)
		return sys.Result{}
	})
	r.On("systemctl").Exits(1)
	p, err := h.Env.BoxPaths(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{p.StateDir, filepath.Dir(p.ConfigDeployed)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := `{"providers": {"acme": {"env": ["ACME_API_KEY"]}}}` + "\n"
	if err := os.WriteFile(p.ConfigDeployed, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Deps{S: h.Env.Session, P: p, Env: &h.Env.Env,
		Actor: Actor{Via: ViaWeb, Session: "0123abcd", LoginAt: clitest.Now.Add(-time.Minute)}}
	return &credWorld{t: t, root: root, env: env, h: h, d: d}
}

// newModelWorld: the OpenCode stub answers from tests/fixtures/opencode.
func newModelWorld(t *testing.T) *credWorld { t.Helper(); return newModelWorldWith(t, nil, nil) }

func newModelWorldWith(t *testing.T, vars map[string]string, first func(r *systest.FakeRunner)) *credWorld {
	t.Helper()
	w := newCredWorldWith(t, vars, first)
	repo, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(repo, "tests", "stubs", "opencode")
	w.env["ABOX_ADMIN_USER"] = "tester"
	w.env["OPENCODE_BIN_PATH"] = stub
	w.env["TMPDIR"] = t.TempDir()
	home := filepath.Join(w.root, "home", "tester")
	w.h.Runner.On("getent", "passwd", "tester").Prints("tester:x:1000:1000::" + home + ":/bin/bash\n")
	w.h.Runner.CatalogServes(stub, "opencode")
	for op, file := range map[string]string{"integration.list": "integration-list.json", "provider.list": "provider-list.json",
		"model.list": "model-list.json"} {
		data, err := os.ReadFile(filepath.Join(repo, "tests", "fixtures", "opencode", file))
		if err != nil {
			t.Fatal(err)
		}
		w.h.Runner.On(stub, "api", op).Prints(string(data))
	}
	admin := `{"schema_version": 4, "admin_user": "tester", "repos": [], "limits": {},
  "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash"}}}}` + "\n"
	if err := os.MkdirAll(filepath.Join(home, ".abox"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.adminFile(), []byte(admin), 0o600); err != nil {
		t.Fatal(err)
	}
	deployed := `{"providers": {"acme": {"settings": {"baseURL": "https://llm.acme.test/v1"}, "env": ["ACME_API_KEY"],
    "models": {"big": {"name": "Acme Big"}}}},
  "extensions": {"opencode": {"models": {"default": "deepseek/deepseek-flash", "roles": {"reviewer": "groq/allam-2-7b"}}}}}` + "\n"
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(deployed), 0o644); err != nil {
		t.Fatal(err)
	}
	return w
}

// deploy: text as the box's deployed configuration.
func (w *credWorld) deploy(text string) {
	w.t.Helper()
	if err := os.WriteFile(w.d.P.ConfigDeployed, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *credWorld) adminFile() string {
	return filepath.Join(w.root, "home", "tester", ".abox", "config.json")
}

func (w *credWorld) opencode() string {
	w.t.Helper()
	data, err := os.ReadFile(w.adminFile())
	if err != nil {
		w.t.Fatal(err)
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(box.FieldOf(box.FieldOf(doc, "extensions"), "opencode"), "models"))))
}

func (w *credWorld) probeAnswers(code int, lines string) {
	w.h.Runner.On("systemd-run").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{ExitCode: code, Stdout: []byte(lines)}
	})
}

func (w *credWorld) set(args string) (Answer, string) {
	w.t.Helper()
	a, line := w.ask("model.set", strings.TrimSuffix(args, "}")+`,"step":"plan"}`)
	if !a.OK {
		return a, line
	}
	return w.ask("model.set", strings.TrimSuffix(args, "}")+`,"step":"apply","digest":"`+a.Result.(*Planned).Digest+`"}`)
}

func (w *credWorld) ask(op, args string) (Answer, string) {
	w.t.Helper()
	line := `{"v":1,"id":"0123456789abcdef","op":"` + op + `","args":` + args +
		`,"actor":{"session":"0123abcd","login_at":"` + w.d.Actor.LoginAt.Format(time.RFC3339) + `"}}`
	req, o, login, err := ParseRequest([]byte(line), Lookup)
	if err != nil {
		w.t.Fatalf("%s: %v", op, err)
	}
	d := WebDeps(w.d, req, login)
	a := Handle(context.Background(), d, o, req)
	return a, string(a.Line())
}

func (w *credWorld) swept(answers ...string) {
	w.t.Helper()
	texts := map[string]string{}
	for i, a := range answers {
		texts["answer "+string(rune('1'+i))] = a
	}
	for name, path := range map[string]string{"the audit trail": AuditPath(w.d.P), "probes.json": apply.ProbesPath(w.d.P)} {
		if data, err := os.ReadFile(path); err == nil {
			texts[name] = string(data)
		}
	}
	texts["the output"] = w.h.Out.String() + w.h.Err.String()
	for _, c := range w.h.Runner.Recorded() {
		texts["a command line"] += c.Cmd.Describe() + " " + strings.Join(c.Cmd.Env, " ") + "\n"
	}
	for _, v := range append(sweep(w.t), w.secrets...) {
		for name, text := range texts {
			if strings.Contains(text, v) {
				w.t.Errorf("%s holds a fixture's secret value", name)
			}
		}
	}
}

func (w *credWorld) sealedOnStdin(value string) {
	w.t.Helper()
	for _, c := range w.h.Runner.Recorded() {
		if strings.HasPrefix(c.Cmd.Describe(), "systemd-creds encrypt") {
			if string(c.Stdin) != value {
				w.t.Errorf("systemd-creds encrypt read %d bytes, not the value", len(c.Stdin))
			}
			return
		}
	}
	w.t.Error("nothing was sealed")
}

func (w *credWorld) audit() []AuditEntry {
	w.t.Helper()
	data, err := os.ReadFile(AuditPath(w.d.P))
	if err != nil {
		w.t.Fatal(err)
	}
	var out []AuditEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			w.t.Fatalf("an audit line that is not JSON: %v", err)
		}
		out = append(out, e)
	}
	return out
}

func (w *credWorld) probes() box.ProbeRecords {
	w.t.Helper()
	path := apply.ProbesPath(w.d.P)
	info, err := os.Stat(path)
	if err != nil {
		w.t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		w.t.Errorf("probes.json is %v, want 0600", info.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	return box.ParseProbeRecords(data)
}

func TestTheWebsValuesAreOneLine(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	var lines []string
	a, line := w.ask("provider.login", `{"id":"acme","key":"two\nlines","test":false}`)
	lines = append(lines, line)
	if a.OK || a.Error.Kind != KindBadRequest || !strings.HasPrefix(a.Error.Detail, "key is not one line of text") {
		t.Errorf("provider.login: %s", line)
	}
	a, line = w.ask("provider.login", `{"id":"Not An Id","key":"`+fixtureKey+`"}`)
	lines = append(lines, line)
	if a.OK || a.Error.Kind != KindBadRequest || a.Error.Detail != "id is not a provider id" {
		t.Errorf("provider.login of a bad id: %s", line)
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			t.Errorf("a refused request sealed: %s", c)
		}
	}
	for _, e := range w.audit() {
		if e.Outcome != "refused" {
			t.Errorf("a refusal audited as %s", e.Outcome)
		}
	}
	w.swept(lines...)
}

func TestAStaleLoginSealsNothing(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	w.d.Actor.LoginAt = clitest.Now.Add(-FreshLogin - time.Minute)
	a, line := w.ask("provider.login", `{"id":"acme","key":"`+fixtureKey+`","test":false}`)
	if a.OK || a.Error.Kind != KindFreshLogin {
		t.Fatalf("%s", line)
	}
	if len(w.h.Runner.Calls()) != 0 {
		t.Errorf("ran %q", w.h.Runner.Calls())
	}
	if e := w.audit(); len(e) != 1 || e[0].Op != "provider.login" || e[0].Outcome != "refused" {
		t.Errorf("%+v", e)
	}
	// a read is not sensitive: an old login may look
	if a, line := w.ask("provider.list", `{}`); !a.OK {
		t.Errorf("provider.list: %s", line)
	}
	w.swept(line)
}

// A provider's --no-test login and logout drop the record (the last probe was the previous key's).
func TestTheWebLogsAProviderInAndOut(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	name := "abox-provider-acme.cred"
	a, line := w.ask("provider.login", `{"id":"acme","key":"`+fixtureKey+`","test":false}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if res := a.Result.(*LoggedIn); !res.Sealed || res.Probe != nil || res.Applied {
		t.Errorf("%s", line)
	}
	w.sealedOnStdin(fixtureKey)
	if _, err := os.Stat(filepath.Join(w.root, "etc", "credstore.encrypted", name)); err != nil {
		t.Errorf("no sealed key: %v", err)
	}
	list, listLine := w.ask("provider.list", `null`)
	var acme *ProviderEntry
	for i, p := range list.Result.(*ProviderView).Providers {
		if p.ID == "acme" {
			acme = &list.Result.(*ProviderView).Providers[i]
		}
	}
	if acme == nil || !acme.Sealed {
		t.Errorf("provider.list: %s", listLine)
	}
	out, outLine := w.ask("provider.logout", `{"id":"acme"}`)
	if !out.OK || !out.Result.(*Removed).Removed {
		t.Fatalf("%s", outLine)
	}
	entries := w.audit()
	if len(entries) != 2 || entries[0].Args["provider"] != "acme" || entries[0].Args["test"] != false ||
		entries[1].Op != "provider.logout" || entries[1].Args["provider"] != "acme" {
		t.Errorf("the audit trail: %+v", entries)
	}
	w.swept(line, listLine, outLine)
}

func TestAnUntestableProviderIsRecordedSo(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	a, line := w.ask("provider.login", `{"id":"acme","key":"`+fixtureKey+`","test":true}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	res := a.Result.(*LoggedIn)
	if res.Probe == nil || res.Probe.OK != nil || res.Probe.Verdict != box.ProbeUntestable {
		t.Errorf("%s", line)
	}
	w.swept(line)
}

func TestAWriteWaitsForTheApplyLock(t *testing.T) {
	w := newCredWorld(t)
	held, err := sys.AcquireApplyLock(context.Background(), w.d.P.Etc, func(string) string { return "" }, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := engine.ApplyLockWait
	engine.ApplyLockWait = 300 * time.Millisecond
	defer func() { engine.ApplyLockWait = old }()
	a, line := w.ask("provider.login", `{"id":"acme","key":"`+fixtureKey+`","test":false}`)
	if a.OK || a.Error.Kind != KindConflict || !strings.Contains(a.Error.Detail, "is changing this box") {
		t.Fatalf("%s", line)
	}
	for _, c := range w.h.Runner.Calls() {
		if strings.HasPrefix(c, "systemd-creds encrypt") {
			t.Errorf("sealed under another's lock: %s", c)
		}
	}
	held.Release()
	if a, line := w.ask("provider.login", `{"id":"acme","key":"`+fixtureKey+`","test":false}`); !a.OK {
		t.Fatalf("after the release: %s", line)
	}
	w.swept(line)
}

func TestACredentialErrorKeepsTheCLIsKind(t *testing.T) {
	t.Parallel()
	w := newCredWorld(t)
	w.d.Actor = Actor{Via: ViaCLI, User: "tester"}
	_, err := Do(context.Background(), w.d, Must("model.set"), ModelSetArgs{Target: "middle"})
	if KindOf(err) != KindBadRequest {
		t.Fatalf("%v", err)
	}
	_, err = Do(context.Background(), w.d, Must("provider.logout"), ProviderArgs{ID: "acme"})
	var e *Error
	if !errors.As(err, &e) || e.Err == nil {
		t.Fatalf("logout of a provider with no key: %v", err)
	}
}

func TestARefusedKeyLeavesNoModelBehind(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	w.probeAnswers(1, "llm: failed (401)\n")
	d := w.d
	d.Actor = Actor{Via: ViaCLI, User: "tester"}
	ctx := context.Background()
	res, err := Do(ctx, d, Must("model.set"), ModelSetArgs{Target: "default", Ref: "groq/allam-2-7b", Step: StepPlan})
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(w.root, "k.env")
	if err := os.WriteFile(key, []byte("provider_groq="+fixtureKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Do(ctx, d, Must("model.set"), ModelSetArgs{Target: "default", Ref: "groq/allam-2-7b", Step: StepApply,
		Digest: res.(*Planned).Digest, SecretFile: key})
	if err == nil {
		t.Fatalf("a refused key set the model: %s%s %v", w.h.Out.String(), w.h.Err.String(), w.h.Runner.Calls())
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash"}` {
		t.Errorf("the refused change stayed: %s", got)
	}
	if len(w.backups()) != 1 {
		t.Errorf("the backups: %v", w.backups())
	}
}

// model.set refuses an unknown role or variant, and a role with default or small; nothing changes.
func TestTheWebSetsARolesModel(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	a, line := w.set(`{"target":"role","role":"lead","ref":"groq/allam-2-7b"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	res := a.Result.(*ModelSet)
	if res.Target != "role" || res.Role != "lead" || res.Ref != "groq/allam-2-7b" || res.Found == nil || !*res.Found ||
		res.Price != "no price" || res.KeySealed {
		t.Errorf("%s", line)
	}
	if a, line := w.set(`{"target":"role","role":"builder","ref":"deepseek/deepseek-flash#high"}`); !a.OK {
		t.Fatalf("%s", line)
	}
	want := `{"default":"deepseek/deepseek-flash","roles":{"lead":"groq/allam-2-7b","builder":"deepseek/deepseek-flash#high"}}`
	if got := w.opencode(); got != want {
		t.Errorf("the admin's opencode: %s\nwant %s", got, want)
	}
	for args, kind := range map[string]Kind{
		`{"target":"role","role":"boss","ref":"groq/allam-2-7b"}`:            KindBadRequest,
		`{"target":"role","ref":"groq/allam-2-7b"}`:                          KindBadRequest,
		`{"target":"default","role":"lead","ref":"groq/allam-2-7b"}`:         KindBadRequest,
		`{"target":"role","role":"lead","ref":"deepseek/deepseek-flash#no"}`: KindRefused,
		`{"target":"role","role":"lead","ref":"not a model"}`:                KindRefused,
	} {
		a, line := w.set(args)
		if a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}
	if got := w.opencode(); got != want {
		t.Errorf("a refusal changed the admin's opencode: %s", got)
	}
	if a, line := w.set(`{"target":"role","role":"lead","clear":true}`); !a.OK || a.Result.(*ModelSet).Ref != "" {
		t.Fatalf("%s", line)
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash","roles":{"builder":"deepseek/deepseek-flash#high"}}` {
		t.Errorf("after clearing lead: %s", got)
	}
	if a, line := w.set(`{"target":"role","role":"builder","clear":true}`); !a.OK {
		t.Fatalf("%s", line)
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash"}` {
		t.Errorf("after clearing the last role: %s", got)
	}
	var roles []string
	for _, e := range w.audit() {
		if e.Args["target"] == "role" {
			roles = append(roles, fmt.Sprint(e.Args["role"], " ", e.Outcome))
		}
	}
	if strings.Join(roles, ",") != "lead ok,lead ok,builder ok,builder ok,lead refused,lead refused,lead ok,lead ok,builder ok,builder ok" {
		t.Errorf("the audit's roles: %v", roles)
	}
}

// model.set's target abox sets and clears models.abox as small's; the audit names the target.
func TestTheWebSetsTheAboxModel(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	a, line := w.set(`{"target":"abox","ref":"groq/allam-2-7b"}`)
	if !a.OK || a.Result.(*ModelSet).Target != "abox" || a.Result.(*ModelSet).Ref != "groq/allam-2-7b" {
		t.Fatalf("%s", line)
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash","abox":"groq/allam-2-7b"}` {
		t.Errorf("the admin's opencode: %s", got)
	}
	if a, line := w.set(`{"target":"abox","role":"lead","ref":"groq/allam-2-7b"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("a role with abox: %s", line)
	}
	if a, line := w.set(`{"target":"abox","clear":true}`); !a.OK {
		t.Fatalf("%s", line)
	}
	if got := w.opencode(); got != `{"default":"deepseek/deepseek-flash"}` {
		t.Errorf("after clearing: %s", got)
	}
	var targets []string
	for _, e := range w.audit() {
		if e.Op == "model.set" {
			targets = append(targets, fmt.Sprint(e.Args["target"], " ", e.Outcome))
		}
	}
	if strings.Join(targets, ",") != "abox ok,abox ok,abox refused,abox ok,abox ok" {
		t.Errorf("the audit's targets: %v", targets)
	}
}

// catalog.models: the catalog is kept once per binary.
func TestTheCatalogOperation(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	a, line := w.ask("catalog.models", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	c := a.Result.(*box.ModelCatalog)
	byID := map[string]box.CatalogProvider{}
	for _, p := range c.Providers {
		byID[p.ID] = p
	}
	// an extension's model is a user once the extension is installed (none is here)
	if p := byID["deepseek"]; p.KeySealed || !p.Testable || strings.Join(p.UsedBy, ",") != "default model" {
		t.Errorf("deepseek: %+v", p)
	}
	if p := byID["groq"]; strings.Join(p.UsedBy, ",") != "role reviewer" {
		t.Errorf("groq: %+v", p)
	}
	if p := byID["acme"]; !p.Custom || !p.OneKey || !p.Testable {
		t.Errorf("acme: %+v", p)
	}
	refs := map[string]bool{}
	for _, m := range c.Models {
		refs[m.Ref] = true
	}
	if !refs["acme/big"] || !refs["deepseek/deepseek-flash"] || len(c.Models) != 10 {
		t.Errorf("%d models: %v", len(c.Models), refs)
	}
	if Must("catalog.models").AnswerMax < len(line) {
		t.Errorf("the answer (%d bytes) passes its own limit", len(line))
	}
	w.swept(line)
}

// catalog.models with a question: the harness searches and pages (the core passes it on), the box's own entries join.
func TestTheCatalogOperationAsksTheHarness(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	a, line := w.ask("catalog.models", `{"query":"FLASH"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	c := a.Result.(*box.ModelCatalog)
	for _, m := range c.Models {
		if !strings.Contains(strings.ToLower(m.Ref+m.Name), "flash") {
			t.Errorf("%s does not hold the query", m.Ref)
		}
	}
	if len(c.Models) == 0 {
		t.Error("no model holds flash")
	}
	a, line = w.ask("catalog.models", `{"limit":1}`)
	if c := a.Result.(*box.ModelCatalog); !a.OK || len(c.Models) > 2 || c.Next == "" {
		t.Errorf("one a page: %s", line)
	}
	for _, bad := range []string{`{"limit":-1}`, `{"provider":"Not An Id"}`, `{"nope":1}`} {
		if a, _ := w.ask("catalog.models", bad); a.OK {
			t.Errorf("%s answered", bad)
		}
	}
}

// pemLines are a PEM key's body lines, each a secret the sweep looks for (the key is generated, never committed).
func pemLines(key string) []string {
	var out []string
	for _, line := range strings.Split(key, "\n") {
		if line != "" && !strings.HasPrefix(line, "-----") {
			out = append(out, line)
		}
	}
	return out
}

// auth.test runs each extension's test op; auth.status lists the declared credentials, no GitHub words.
func TestAuthTestRunsEachExtensionsTestOp(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	// each record holds its consented manifest, as an install writes it
	record := func(id, more string) string {
		installed := w.outsideExt(id, more)
		data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), id, "tree", "extension.json"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(installed, "}") + `,"manifest":` + strings.TrimSpace(string(data)) + `}`
	}
	alpha := record("alpha", `, "credentials": {"alpha_key": {"supplied": true}},
  "ops": {"test": {"summary": "Test alpha's key", "run": ["/bin/true"], "credentials": ["alpha_key"]}}`)
	beta := record("beta", `, "credentials": {"beta_key": {"supplied": true}}`)
	delta := record("delta", `, "ops": {"test": {"summary": "Test delta", "run": ["/bin/true"]}}`)
	gamma := record("gamma", `, "ops": {"test": {"summary": "Test gamma", "run": ["/bin/true"]}}`)
	// an older record's test op that writes is not run (ext validate refuses it now)
	eps := record("eps", `, "ops": {"test": {"summary": "Test eps", "run": ["/bin/true"]}}`)
	eps = strings.Replace(eps, `"summary": "Test eps",`, `"summary": "Test eps", "write": true,`, 1)
	w.installed(alpha + "," + beta + "," + gamma + "," + delta + "," + eps)
	w.h.Runner.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		switch words := strings.Join(c.Args, " "); {
		case strings.Contains(words, "gamma"):
			return sys.Result{Stdout: []byte(`{"result":{"error":"gamma's service is not configured"}}`)}
		case strings.Contains(words, "delta"):
			return sys.Result{Stdout: []byte(`{"result":{"ok":false,"key":{"ok":false,"error":"rejected"}}}`)}
		}
		return sys.Result{Stdout: []byte(`{"result":{"login":"alpha-bot"}}`)}
	})
	a, line := w.ask("auth.test", `{}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	if r := a.Result.(*ExtTested).Results["eps"]; r.OK || !strings.Contains(r.Error, "cannot be tested") {
		t.Errorf("eps: %+v", r)
	}
	clitest.Golden(t, "auth-test-extensions.json", line+"\n")
	if a, line := w.ask("auth.test", `{"id":"alpha"}`); !a.OK || !a.Result.(*ExtTested).OK || len(a.Result.(*ExtTested).Results) != 1 {
		t.Errorf("alpha alone: %s", line)
	}
	if a, line := w.ask("auth.test", `{"id":"beta"}`); a.OK || a.Error.Kind != KindBadRequest || !strings.Contains(a.Error.Detail, "declares no op named test") {
		t.Errorf("beta: %s", line)
	}
	a, line = w.ask("auth.status", `null`)
	owners := map[string]string{}
	for _, c := range a.Result.(*AuthView).Credentials {
		owners[c.Name] = c.Owner
	}
	if owners["alpha_key"] != "alpha" || owners["beta_key"] != "beta" || strings.Contains(line, "github") {
		t.Errorf("auth.status: %s", line)
	}
}

// The repo host's probe shows under its provider's credentials only.
func TestTheRepoHostsProbeIsShownUnderItsExtensionsCredentials(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	record := func(id, more string) string {
		installed := w.outsideExt(id, more)
		data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), id, "tree", "extension.json"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(installed, "}") + `,"manifest":` + strings.TrimSpace(string(data)) + `}`
	}
	forge := record("forge", `, "credentials": {"forge_token": {"supplied": true}, "forge_key": {"supplied": true}}`)
	other := record("other", `, "credentials": {"other_key": {"supplied": true}}`)
	w.installed(forge + "," + other)
	ok := true
	data, err := json.Marshal(box.ProbeRecords{V: 1, Probes: map[string]box.ProbeRecord{
		"forge": {At: "2026-11-27T00:00:00Z", OK: &ok, Verdict: box.ProbeOK, Login: "forge-bot"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(apply.ProbesPath(w.d.P)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(apply.ProbesPath(w.d.P), data, 0o600); err != nil {
		t.Fatal(err)
	}
	a, line := w.ask("auth.status", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	logins := map[string]string{}
	for _, c := range a.Result.(*AuthView).Credentials {
		if c.Probe != nil {
			logins[c.Name] = c.Probe.Login
		}
	}
	if logins["forge_token"] != "forge-bot" || logins["forge_key"] != "forge-bot" || logins["other_key"] != "" {
		t.Errorf("probes %v: %s", logins, line)
	}
}

// catalog.models passes the providers whose key is sealed: the harness lists their models first.
func TestTheCatalogListsTheSealedProvidersFirst(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	store := filepath.Join(w.root, "etc", "credstore.encrypted")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "abox-provider-groq.cred"), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, line := w.ask("catalog.models", `null`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	c := a.Result.(*box.ModelCatalog)
	var order []string
	for _, m := range c.Models {
		if p, _, _ := strings.Cut(m.Ref, "/"); len(order) == 0 || order[len(order)-1] != p {
			order = append(order, p)
		}
	}
	if len(order) < 2 || order[0] != "groq" || slices.Contains(order[1:], "groq") {
		t.Errorf("the providers' order: %v", order)
	}
}

// An extension whose credentials its own ops seal (set_by), the one its mode uses not sealed (only the other mode's
// is), is not connected yet: its test is not run, and the row names the op that connects it.
func TestAuthTestSaysNotConnectedYetForTheModesCredential(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	more := `, "options": {"auth": {"type": "string", "enum": ["app", "token"], "default": "app", "description": "d"}},
  "credentials": {"forge_token": {"supplied": true, "set_by": "set_token", "when": {"auth": "token"}},
    "forge_app_key": {"supplied": true, "set_by": "set_app", "when": {"auth": "app"}}},
  "ops": {"set_app": {"summary": "s", "run": ["/bin/true"]}, "set_token": {"summary": "s", "run": ["/bin/true"]},
    "test": {"summary": "Test forge", "run": ["/bin/true"], "credentials": ["forge_token", "forge_app_key"]}}`
	installed := w.outsideExt("forge", more)
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), "forge", "tree", "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.installed(strings.TrimSuffix(installed, "}") + `,"manifest":` + strings.TrimSpace(string(data)) + `}`)
	path := (&sys.Credstore{FS: w.d.S.FS, Paths: w.d.P}).File("forge_token")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, line := w.ask("auth.test", `{"id":"forge"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	got := a.Result.(*ExtTested)
	if r := got.Results["forge"]; got.OK || r.OK || r.Error != "" || r.NotConnected != "sudo abox ext op forge set_app" {
		t.Errorf("forge: %s", line)
	}
	for _, c := range w.h.Runner.Recorded() {
		if c.Cmd.Name == "systemd-run" {
			t.Errorf("the test ran: %s", c.Cmd.Describe())
		}
	}
}

// After an add, an extension whose own op seals its credential, not sealed yet, names its connect command (the
// step between ext add github and github setup read as broken).
func TestAnAddNamesTheConnectCommand(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	more := `, "credentials": {"forge_token": {"supplied": true, "set_by": "set_token"}},
  "ops": {"set_token": {"summary": "s", "run": ["/bin/true"]},
    "test": {"summary": "Test forge", "run": ["/bin/true"], "credentials": ["forge_token"]}}`
	installed := w.outsideExt("forge", more)
	data, err := os.ReadFile(filepath.Join(box.OutsideCatalog(w.d.P), "forge", "tree", "extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	w.installed(strings.TrimSuffix(installed, "}") + `,"manifest":` + strings.TrimSpace(string(data)) + `}`)
	_, a := w.planThenApply("ext.add", `{"id":"forge","allow_root_equivalent":true}`)
	if !a.Applied || a.NotConnected != "sudo abox ext op forge set_token" {
		t.Errorf("the add's next step: applied %v, not connected %q", a.Applied, a.NotConnected)
	}
}
