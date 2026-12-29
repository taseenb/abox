package ask_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/ask"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testkey"
)

// Secret-looking values, one planted in each source the context's builder reads or sits beside. The prefixes are
// joined at run time, so the tracked-secrets guard (tests/secrets.test.sh) never sees a key-shaped literal.
var planted = map[string]string{
	"a provider's sealed key":         "sk-" + "PLANTEDsealedProviderKey0123456789",
	"a provider's URL credentials":    "PLANTEDbaseUrlPassword",
	"an extension option's token":     "ghp_" + "PLANTEDextensionOptionToken0123456789",
	"an extension option's key":       "PLANTED-extension-option-api-key",
	"a repository's setup token":      "PLANTED-repository-setup-token",
	"a repository URL's credentials":  "PLANTEDrepoUrlPassword",
	"the App's private key":           "PLANTEDappPrivateKeyBody",
	"a sealed secret's value":         testkey.Of("stripe-live", "PLANTEDsealedSecretValue"),
	"an environment value":            "sk-" + "PLANTEDenvironmentValue0123456789",
	"a model reference's secret":      "sk-" + "PLANTEDmodelReference0123456789",
	"the doctor's logged key":         "sk-" + "PLANTEDdoctorLoggedKey0123456789",
	"agentd's error text":             "ghp_" + "PLANTEDagentdErrorToken0123456789ab",
	"an extension's recorded inputs":  "PLANTEDrecordedInputsDigest",
	"an extension's recorded version": "ghp_" + "PLANTEDextensionVersion0123456789abcd",
}

const plantedConfig = `{
  "schema_version": 4,
  "admin_user": "tester",
  "repos": [
    {"slug": "acme/web", "base": "main", "setup": ["export TOKEN=PLANTED-repository-setup-token"]},
    {"slug": "acme/old", "enabled": false},
    {"slug": "https://bot:PLANTEDrepoUrlPassword@git.example.test/acme/api"}
  ],
  "providers": {
    "deepseek": {
      "env": ["DEEPSEEK_API_KEY"],
      "settings": {"baseURL": "https://user:PLANTEDbaseUrlPassword@llm.example.test/v1"},
      "models": {"flash": {"modelID": "deepseek-flash", "cost": {"input": 0.15, "output": 0.6}}}
    }
  },
  "limits": {"max_fix_loops": 2, "max_cost_per_day_usd": 15, "max_parallel_runs": 3},
  "extensions": {
    "docker": {},
    "hindsight": {"llm": {"provider": "deepseek", "model": "x", "api_key": "PLANTED-extension-option-api-key"}},
    "HARNESS": {
      "token": "OPTION_TOKEN",
      "models": {"default": "deepseek/deepseek-flash", "abox": "acme/MODEL_SECRET",
        "roles": {"reviewer": "zai/glm-5#high"}}
    }
  }
}`

type world struct {
	t    *testing.T
	root string
	p    box.Paths
	s    sys.Session
	env  map[string]string
	down map[string]bool
}

// harness: the release's default harness, the box's (its models are the configuration's).
func harness() clitest.HarnessFixture { return clitest.ReleaseHarness(box.DefaultHarness()) }

// config: plantedConfig for the default harness, its planted values in place.
func config() string {
	return strings.NewReplacer(`"HARNESS"`, `"`+box.DefaultHarness()+`"`,
		"OPTION_TOKEN", planted["an extension option's token"],
		"MODEL_SECRET", planted["a model reference's secret"]).Replace(plantedConfig)
}

// harnessUnit: the harness's unit, as the core derives it from its manifest.
func harnessUnit(t *testing.T) string {
	t.Helper()
	var m ext.Manifest
	if err := json.Unmarshal(manifestOf(t), &m); err != nil {
		t.Fatal(err)
	}
	return ext.HarnessUnit(&m)
}

func manifestOf(t *testing.T) []byte {
	t.Helper()
	var rec struct {
		Manifest json.RawMessage `json:"manifest"`
	}
	if err := json.Unmarshal(clitest.HarnessRecord(t, harness()), &rec); err != nil {
		t.Fatal(err)
	}
	return rec.Manifest
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := t.TempDir()
	w := &world{t: t, root: root, down: map[string]bool{},
		env: map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1", "DEEPSEEK_API_KEY": planted["an environment value"]}}
	unit := harnessUnit(t)
	instance, _ := json.Marshal(map[string]any{"schema": "abox/instance@1", "schema_version": 1,
		"account": map[string]any{"name": "abox", "uid": 1001, "group": "abox", "home": root + "/home/abox"},
		"extensions": map[string]any{
			box.DefaultHarness(): clitest.HarnessRecord(t, harness()),
			"docker": map[string]any{"v": 3, "origin": "abox", "version": "1.0.0", "status": "installed",
				"inputs": map[string]string{"abox-docker.service": planted["an extension's recorded inputs"]}},
			"outside-hello": map[string]any{"v": 3, "origin": "outside", "version": "2.0.0", "status": "failed"},
			"outside-odd":   map[string]any{"v": 3, "origin": "outside", "version": planted["an extension's recorded version"], "status": "installed"},
		}})
	w.write("etc/abox/instance.json", string(instance), 0o644)
	w.write("etc/abox/config.json", config(), 0o644)
	w.write("etc/credstore.encrypted/abox-provider-deepseek.cred", planted["a provider's sealed key"], 0o600)
	w.write("etc/credstore.encrypted/abox-app-key.cred", "-----BEGIN RSA PRIVATE "+"KEY-----\n"+planted["the App's private key"]+
		"\n-----END RSA PRIVATE KEY-----\n", 0o600)
	w.write("etc/credstore.encrypted/abox-secret-acme-web-STRIPE_KEY.cred", planted["a sealed secret's value"], 0o600)
	for _, u := range []string{unit, "abox-agentd.service", "abox-web.service"} {
		w.write("etc/systemd/system/"+u, "[Unit]\n", 0o644)
	}
	w.write("home/abox/.local/state/abox/status.json", `{"state":"error","error":"`+planted["agentd's error text"]+`"}`, 0o600)
	w.doctorLog("20261203T100000Z", "  [ok]   platform — ubuntu 26.04\n  [warn] kill switch — agentd is NOT paused\n"+
		"  [fail] provider deepseek — the key "+planted["the doctor's logged key"]+" is refused\n")
	run := &systest.FakeRunner{}
	run.On("systemctl").Responds(func(c sys.Cmd) sys.Result {
		if c.Args[0] == "show" {
			return systest.ShowStates(c, func(unit string) (string, string) {
				if w.down[unit] {
					return "failed", "enabled"
				}
				return "active", "enabled"
			})
		}
		return sys.Result{Stdout: []byte("active\n")}
	})
	w.s = sys.Session{Getenv: func(k string) string { return w.env[k] }, Now: func() time.Time { return clitest.Now },
		FS: sys.OSFS{NoSync: true}, Runner: run, HTTP: sys.StubViaRunner{}}
	p, err := box.PathsFromEnv(w.s.Getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	return w
}

func (w *world) write(rel, body string, mode os.FileMode) {
	w.t.Helper()
	path := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
}

// doctorLog writes a doctor run's log at stamp and links latest-doctor.log to it, as `abox doctor` does.
func (w *world) doctorLog(stamp, text string) {
	w.t.Helper()
	w.write("var/log/abox/doctor-"+stamp+".log", text, 0o640)
	link := filepath.Join(w.root, "var", "log", "abox", "latest-doctor.log")
	_ = os.Remove(link)
	if err := os.Symlink(filepath.Join(w.root, "var", "log", "abox", "doctor-"+stamp+".log"), link); err != nil {
		w.t.Fatal(err)
	}
}

// skills: two small skills, so a test reads its own words.
func skills(name string) (string, map[string]string, error) {
	return "the " + name + " skill's SKILL.md", map[string]string{
		"references/commands.md": "the " + name + " commands reference",
		"references/config.md":   "the " + name + " config reference",
		"references/other.md":    "the " + name + " other reference",
	}, nil
}

func (w *world) build(question string, ext bool, client *ask.Client) string {
	w.t.Helper()
	text, err := ask.Build(ask.Inputs{Ctx: context.Background(), S: w.s, P: w.p, Question: question, Ext: ext, Client: client, Skill: skills})
	if err != nil {
		w.t.Fatal(err)
	}
	return text
}

var prod = &ask.Client{Version: "0.21.5", OS: "darwin", Arch: "arm64", Boxes: []string{"prod", "box-1"}, Box: "prod"}

// No secret reaches the context, from any source it reads or sits beside; the allow-listed facts do.
func TestTheContextHoldsTheFactsAndNoSecret(t *testing.T) {
	w := newWorld(t)
	w.down["abox-web.service"] = true
	got := w.build("how do I add a repository?", true, prod)
	for where, v := range planted {
		if strings.Contains(got, v) {
			t.Errorf("the context holds %s", where)
		}
	}
	for _, want := range []string{
		`<skill name="abox" file="SKILL.md">` + "\nthe abox skill's SKILL.md\n</skill>",
		`<skill name="abox" file="references/commands.md">`, `<skill name="abox" file="references/config.md">`,
		`<skill name="abox-extension-developer" file="SKILL.md">`, `<skill name="abox-extension-developer" file="references/other.md">`,
		"<box>\nabox version: dev\n",
		"harness: " + box.DefaultHarness() + " (how its runs sign in: the providers' sealed API keys (deepseek))\n",
		"  default: deepseek/deepseek-flash\n", "  small: the default model\n", "  abox: (not a model reference)\n",
		"  triage: the default model\n", "  reviewer: zai/glm-5#high\n",
		"  docker 1.0.0, installed\n", "  outside-hello 2.0.0, failed, from outside abox\n", "  " + box.DefaultHarness() + " 1.0.0, installed (the harness)\n",
		"repositories:\n  acme/web\n  acme/old (disabled)\n  (an entry that is not owner/name)\n",
		"  max_fix_loops: 2\n", "  max_cost_per_run_usd: unset\n", "  max_cost_per_day_usd: 15\n", "  max_parallel_runs: 3\n",
		"  " + harnessUnit(t) + ": active\n", "  abox-agentd.service: active\n", "  abox-web.service: failed\n",
		"agentd: active, not on standby\n",
		"doctor, last run 2026-12-03 10:00 UTC. Run sudo abox doctor to check again. Its warnings and failures:\n" +
			"  warn: kill switch — agentd is NOT paused\n  fail: provider deepseek — the key [MASKED] is refused\n",
		"<client>\nabox version: 0.21.5\nos and architecture: darwin/arm64\nthe box asked: prod. Run abox -b prod COMMAND to run a command on it\n" +
			"the boxes this client registered: prod, box-1\n</client>\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the context lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "platform") {
		t.Error("the context holds a doctor's ok line: only its warnings and failures")
	}
}

// The context reads every source it names: a planted value it would show proves the test's eye (the masker and the
// allow-list keep each one out, not the test's blindness).
func TestTheNoSecretTestSeesALeak(t *testing.T) {
	w := newWorld(t)
	w.write("etc/abox/config.json", strings.Replace(config(), `"zai/glm-5#high"`, `"zai/PLANTEDvisibleModel"`, 1), 0o644)
	if got := w.build("q", false, nil); !strings.Contains(got, "  reviewer: zai/PLANTEDvisibleModel\n") {
		t.Fatalf("a model reference is not shown as written:\n%s", got)
	}
}

func TestTheExtensionSkillComesWithItsWordsOrAsked(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		question string
		ext      bool
		words    bool
	}{
		{"how do I add a repository?", false, false},
		{"how do I add a repository?", true, false},
		{"How does a PAGE call an op?", false, true},
		{"what goes in extension.json?", false, true},
		{"what does abox ext add do", false, true},
		{"which hooks run first?", false, true},
		{"what is a homepage?", false, false},
		{"what is abox extra?", false, false},
	} {
		if got := ask.AboutExtensions(c.question); got != c.words {
			t.Errorf("%q: about extensions %v, want %v", c.question, got, c.words)
		}
		got := strings.Contains(w.build(c.question, c.ext, nil), `<skill name="abox-extension-developer"`)
		if want := c.ext || c.words; got != want {
			t.Errorf("%q (ext %v): the developer's skill %v, want %v", c.question, c.ext, got, want)
		}
	}
	if len(ask.ExtensionWords) < 8 {
		t.Errorf("the word list: %q", ask.ExtensionWords)
	}
}

// Asked on the box itself: no client facts but that; a box with no doctor run says so.
func TestTheBoxItselfAndNoDoctorRun(t *testing.T) {
	w := newWorld(t)
	_ = os.Remove(filepath.Join(w.root, "var", "log", "abox", "latest-doctor.log"))
	got := w.build("q", false, nil)
	for _, want := range []string{"<client>\nthe question was asked on the box itself, with sudo abox ask\n</client>",
		"doctor: not run on this box yet. Run sudo abox doctor to check it\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	w.doctorLog("20261204T080000Z", "  [ok]   platform — fine\n")
	w.write("etc/abox/STANDBY", "", 0o644)
	w.down["abox-agentd.service"] = true
	got = w.build("q", false, nil)
	for _, want := range []string{"doctor (last run 2026-12-04 08:00 UTC): no warning, no failure\n",
		"agentd: failed, on standby, so no new work starts. Run sudo abox standby off to end it\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

// Asked in the box's web UI without a client: the client block says so, names the web UI's pages and gives commands as
// on a client; a client's facts win over the web (the CLI asked through the web server).
func TestAskedInTheWebUI(t *testing.T) {
	w := newWorld(t)
	text, err := ask.Build(ask.Inputs{Ctx: context.Background(), S: w.s, P: w.p, Question: "q", Web: true, Skill: skills})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<client>\nthe question was asked in this box's web UI (a browser, not an abox client)",
		"Settings", "Configuration", "abox COMMAND"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "sudo abox ask") {
		t.Errorf("says the box itself:\n%s", text)
	}
	text, err = ask.Build(ask.Inputs{Ctx: context.Background(), S: w.s, P: w.p, Question: "q", Web: true, Client: prod, Skill: skills})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "the box asked: prod") || strings.Contains(text, "web UI") {
		t.Errorf("a client's facts:\n%s", text)
	}
}

// Over the harness's bound: the references go first, the last one first; a SKILL.md never; then the context is refused.
func TestTheContextStaysWithinTheBound(t *testing.T) {
	w := newWorld(t)
	big := strings.Repeat("x", ask.ContextMax/2)
	fat := func(name string) (string, map[string]string, error) {
		return "the " + name + " SKILL.md", map[string]string{"references/commands.md": "small commands", "references/config.md": big,
			"references/zz.md": big}, nil
	}
	got, err := ask.Build(ask.Inputs{S: w.s, P: w.p, Question: "q", Ext: true, Skill: fat})
	switch {
	case err != nil:
		t.Fatal(err)
	case len(got) > ask.ContextMax:
		t.Fatalf("%d bytes", len(got))
	case !strings.Contains(got, "the abox SKILL.md") || !strings.Contains(got, "the abox-extension-developer SKILL.md"):
		t.Fatal("a SKILL.md was left out")
	case !strings.Contains(got, "small commands") || !strings.Contains(got, `name="abox" file="references/config.md"`):
		t.Fatalf("more than the last references were left out:\n%.400s", got)
	case strings.Contains(got, `file="references/zz.md"`):
		t.Fatal("the last reference was kept")
	}
	huge := func(string) (string, map[string]string, error) { return big + big, nil, nil }
	if _, err := ask.Build(ask.Inputs{S: w.s, P: w.p, Question: "q", Skill: huge}); err == nil || !strings.Contains(err.Error(), "without its references") {
		t.Fatalf("a SKILL.md over the bound: %v", err)
	}
}

// The binary's own skills: abox's SKILL.md and its command and configuration references.
func TestTheContextHoldsTheBinarysSkills(t *testing.T) {
	w := newWorld(t)
	got, err := ask.Build(ask.Inputs{S: w.s, P: w.p, Question: "how do I add a repository?"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<skill name="abox" file="SKILL.md">`, `<skill name="abox" file="references/commands.md">`,
		`<skill name="abox" file="references/config.md">`} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if len(got) > ask.ContextMax {
		t.Errorf("%d bytes", len(got))
	}
}

func TestAClientIsPlainWords(t *testing.T) {
	ok := []*ask.Client{nil, {}, prod, {Version: "0.21.5-dev+abc", OS: "linux", Arch: "amd64", Box: "my_box.1"}}
	for _, c := range ok {
		if err := c.Check(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	many := make([]string, 65)
	for i := range many {
		many[i] = "b"
	}
	for _, c := range []*ask.Client{{Version: "0.21 5"}, {OS: "linux\nx"}, {Box: strings.Repeat("b", 65)}, {Boxes: []string{"ok", "-x"}},
		{Boxes: many}, {Arch: "sk-" + strings.Repeat("A", 20) + "/x"}} {
		if err := c.Check(); err == nil {
			t.Errorf("%+v passes", c)
		} else if strings.Contains(err.Error(), "AAAA") || strings.Contains(err.Error(), "linux\nx") {
			t.Errorf("the refusal quotes the value: %v", err)
		}
	}
}

// An extension question holds the developer skill as `abox skills export` writes it: its hand-written files and the
// references made from the extension code (the manifest's reference, its schema, ext init's example), within the bound.
func TestTheExtensionContextHoldsTheManifestReference(t *testing.T) {
	w := newWorld(t)
	got, err := ask.Build(ask.Inputs{S: w.s, P: w.p, Question: "q", Ext: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<skill name="abox-extension-developer" file="SKILL.md">`,
		`<skill name="abox-extension-developer" file="references/manifest.md">`,
		`<skill name="abox-extension-developer" file="references/schema.json">`,
		`<skill name="abox-extension-developer" file="references/example/extension.json">`,
		`<skill name="abox-extension-developer" file="references/sandbox.md">`} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q", want)
		}
	}
	if strings.Contains(got, `file="references/example/extension.schema.json"`) {
		t.Error("holds the schema twice (the example's copy)")
	}
	if len(got) > ask.ContextMax {
		t.Errorf("%d bytes", len(got))
	}
}

// With the box's facts at their bound the extension context still holds the manifest's schema: the init example's .d.ts
// files (types for the author's editor, 25 KB) are left out, never the schema.
func TestTheExtensionContextHoldsTheSchemaBesideFactsAtTheirBound(t *testing.T) {
	w := newWorld(t)
	fillFacts(t, w)
	got, err := ask.Build(ask.Inputs{S: w.s, P: w.p, Question: "q", Ext: true, Client: prod})
	if err != nil {
		t.Fatal(err)
	}
	if facts := boxBlock(t, got); !strings.HasSuffix(facts, "(the rest left out: too long)\n") {
		t.Fatalf("the facts are not at their bound: %d bytes", len(facts))
	}
	for _, want := range []string{`file="references/schema.json"`, `file="references/manifest.md"`, `file="references/example/extension.json"`} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %s (%d bytes)", want, len(got))
		}
	}
	if held := regexp.MustCompile(`file="[^"]*\.d\.ts"`).FindString(got); held != "" {
		t.Errorf("holds the example's %s", held)
	}
	if len(got) > ask.ContextMax {
		t.Errorf("%d bytes", len(got))
	}
}
