package apply

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestThePlanDigestNamesWhatWasPlanned(t *testing.T) {
	src, deployed := []byte(`{"a":1}`), []byte(`{"a":0}`)
	layer := &AdminSet{Entries: []box.TreeEntry{{Path: "skills/x/SKILL.md", Kind: box.EntryFile, Data: []byte("x")}}}
	base := PlanDigest(src, layer, deployed, true, nil)
	if base != PlanDigest([]byte(`{"a":1}`), layer, []byte(`{"a":0}`), true, nil) {
		t.Fatal("the same inputs, two digests")
	}
	other := &AdminSet{Entries: []box.TreeEntry{{Path: "skills/x/SKILL.md", Kind: box.EntryFile, Data: []byte("y")}}}
	for name, d := range map[string]string{
		"the configuration": PlanDigest([]byte(`{"a":2}`), layer, deployed, true, nil),
		"the admin files":   PlanDigest(src, other, deployed, true, nil),
		"no admin files":    PlanDigest(src, nil, deployed, true, nil),
		"the deployed copy": PlanDigest(src, layer, []byte(`{"a":3}`), true, nil),
		"no deployed copy":  PlanDigest(src, layer, nil, false, nil),
		"framing":           PlanDigest([]byte(`{"a":1}{"a":0}`), layer, nil, true, nil),
		"the extensions":    PlanDigest(src, layer, deployed, true, []byte("mise\x00abox\x00sha256:x\n")),
	} {
		if d == base {
			t.Errorf("%s does not change the digest", name)
		}
	}
}

// An apply given its plan's digest refuses a configuration changed since, under the lock, deploying nothing.
func TestAnApplyRefusesAStalePlan(t *testing.T) {
	w, f := agentWorld(t, "apply/snap-unchanged.txt", "provider_deepseek")
	for _, u := range []string{"abox-opencode.service", "abox-agentd.service"} {
		if err := os.WriteFile(filepath.Join(w.b.P.Systemd, u), []byte("old unit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"systemctl", "rsync", "chmod", "bash", filepath.Join(w.b.P.Tree, "runner", "node_modules", ".bin", "tsx")} {
		f.On(tool)
	}
	w.env["PATH"] = os.Getenv("PATH")
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	w.b.S.Net.(*systest.FakeNet).FreeErr = errors.New("in use")
	sleep = func(time.Duration) {}
	defer func() { sleep = time.Sleep }()
	source := filepath.Join(w.root, "admin.json")
	before, _ := os.ReadFile(w.b.P.ConfigDeployed)
	write := func(model string) {
		t.Helper()
		data := strings.Replace(string(before), `"default": "deepseek/deepseek-flash"`, `"default": "`+model+`"`, 1)
		if err := os.WriteFile(source, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("deepseek/deepseek-pro")
	p := w.b.PlanFor(source)
	if !p.Valid || p.State != PlanChanged || len(p.Units) == 0 || p.Units[0].Unit != serverUnit || p.Units[0].Action != ActionRestart || p.Digest == "" {
		t.Fatalf("plan: %+v", p)
	}
	if err := os.WriteFile(source, append([]byte(strings.Replace(string(before), `"default": "deepseek/deepseek-flash"`, `"default": "deepseek/deepseek-pro"`, 1)), ' ', '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	w.b.Expect = p.Digest
	if err := w.b.Apply(source, false); !errors.Is(err, ErrStale) {
		t.Fatalf("a stale plan applied: %v", err)
	}
	if now, _ := os.ReadFile(w.b.P.ConfigDeployed); string(now) != string(before) {
		t.Fatal("a refused apply deployed")
	}
	w.b.Expect = w.b.PlanFor(source).Digest
	if err := w.b.Apply(source, false); err != nil {
		t.Fatalf("%v\n%s", err, w.err.String())
	}
	if !strings.Contains(strings.Join(w.b.Restarted, ","), "abox-agentd.service") || !strings.HasPrefix(w.b.Backup, w.b.P.ConfigDeployed+".bak.") {
		t.Errorf("restarted %q, backup %q", w.b.Restarted, w.b.Backup)
	}
}

func TestTheDeployedBackupsAreKeptToTen(t *testing.T) {
	w := newWorld(t, "{}\n")
	dest := w.b.P.ConfigDeployed
	var made []string
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("%s.bak.20260101T0000%02dZ", dest, i)
		if err := os.WriteFile(name, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		made = append(made, name)
	}
	if err := w.b.Deploy("admin.json", []byte(`{"a":1}`+"\n"), dest); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(dest + ".bak.*")
	sort.Strings(left)
	if len(left) != DeployedBackupsKept || left[len(left)-1] != w.b.Backup {
		t.Fatalf("kept %d: %q (backup %s)", len(left), left, w.b.Backup)
	}
	for _, gone := range made[:3] {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("an old backup stayed: %s", gone)
		}
	}
}

func TestAnInvalidPlanSaysWhyAsData(t *testing.T) {
	w := newWorld(t, "{}\n")
	source := filepath.Join(w.root, "admin.json")
	doc := `{"schema_version":4,"repos":[{"slug":"o/r","base":"main","bogus":1}],` +
		`"providers":{"custom":{"settings":{"baseURL":"https://me:sk-hidden@api.example.com/v1?x=y"}}}}`
	if err := os.WriteFile(source, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	p := w.b.PlanFor(source)
	if p.Valid || p.Digest != "" || p.BaseDigest == "" {
		t.Fatalf("plan: %+v", p)
	}
	paths := map[string]string{}
	for _, pr := range p.Problems {
		paths[pr.Path] = pr.Message
	}
	if paths["repos[0].bogus"] != "unknown key" {
		t.Errorf("problems: %+v", p.Problems)
	}
	if m := paths["providers.custom.settings.baseURL"]; !strings.Contains(m, "sudo abox provider login custom") {
		t.Errorf("the base URL's user: %q", m)
	}
	data, _ := json.Marshal(p)
	if strings.Contains(string(data), "sk-hidden") {
		t.Error("the plan echoes the base URL's password")
	}
	w.b.PrintPlan(p)
	if !strings.HasPrefix(w.err.String(), source+": schema ") || w.out.Len() != 0 {
		t.Errorf("printed:\n%s\n%s", w.out.String(), w.err.String())
	}
	missing := w.b.PlanFor(filepath.Join(w.root, "none.json"))
	if missing.Valid || len(missing.Problems) != 1 || !strings.HasPrefix(missing.Problems[0].Message, "no admin configuration at ") {
		t.Errorf("a missing file: %+v", missing)
	}
}

// The digest covers the extensions, each by its folder's digest; a lost extension counts by its record's digest.
func TestThePlanDigestCoversTheExtensions(t *testing.T) {
	w := newWorld(t, "{}\n")
	w.b.Src = t.TempDir()
	mise := filepath.Join(w.b.Src, "extensions", "mise")
	if err := os.MkdirAll(filepath.Dir(mise), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sys.CopyTree(filepath.Join(repo(t), "extensions", "mise"), mise); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(mise, "files", "x")
	if err := os.MkdirAll(filepath.Dir(payload), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := []byte(`{"extensions": {"mise": {}}}`)
	base := w.b.digest(src, nil, nil)
	if base != w.b.digest(src, nil, nil) || base == w.b.digest([]byte(`{"extensions": {}}`), nil, nil) {
		t.Fatal("the digest does not follow the configuration's extensions")
	}
	manifest := filepath.Join(mise, "extension.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if !w.b.stale(base, src, nil, nil) {
		t.Error("a byte of the manifest kept the plan fresh")
	}
	if err := os.WriteFile(manifest, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if w.b.stale(base, src, nil, nil) {
		t.Fatal("the same folder made the plan stale")
	}
	if err := os.WriteFile(payload, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !w.b.stale(base, src, nil, nil) {
		t.Error("a byte of a payload file kept the plan fresh")
	}

	record := func(digest string) {
		t.Helper()
		doc := `{"schema":"abox/instance@1","schema_version":1,"extensions":{"gone":{"v":3,"origin":"abox","version":"1.0.0",` +
			`"options_hash":"sha256:x","status":"installed","digest":"` + digest + `"}}}` + "\n"
		if err := os.WriteFile(w.b.P.Instance, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	none := []byte(`{}`)
	record("sha256:a")
	recorded := w.b.digest(none, nil, nil)
	record("sha256:b")
	if !w.b.stale(recorded, none, nil, nil) {
		t.Error("the record's digest does not count")
	}
}

// A plan deploys when the box lacks something it plans: the configuration's values, an admin file, a prompt, the
// slots, a harness's files, a unit's restart or reload, an extension. Only a plan of none deploys nothing, so only it
// says the box already has the change.
func TestAPlanDeploysWhatTheBoxLacks(t *testing.T) {
	none := func() *Plan {
		return &Plan{State: PlanIdentical, Admin: &PlanAdmin{Present: true}, Prompts: &PlanPrompts{Present: true},
			Harness: PlanHarness{ID: "opencode", State: HarnessUnchanged}, Units: []UnitAction{{Unit: "abox-agentd.service", Action: ActionNone}},
			Extensions: []ext.Change{}}
	}
	if p := none(); p.Deploys() {
		t.Error("a plan of nothing deploys")
	}
	if p := none(); func() bool { p.State = PlanLayoutOnly; return p.Deploys() }() {
		t.Error("a plan of the layout only deploys")
	}
	if p := none(); func() bool { p.Harness.State = HarnessInvalid; return p.Deploys() }() {
		t.Error("an invalid harness deploys")
	}
	for name, change := range map[string]func(p *Plan){
		"the values":      func(p *Plan) { p.State = PlanChanged },
		"a new config":    func(p *Plan) { p.State = PlanNew },
		"an admin file":   func(p *Plan) { p.Admin.Changes = []PlanLayerChange{{}} },
		"a prompt":        func(p *Plan) { p.Prompts.Changes = []PlanPrompt{{}} },
		"the slots":       func(p *Plan) { p.Slots = &PlanSlots{From: 2, To: 3} },
		"the harness":     func(p *Plan) { p.Harness.State = HarnessChanged },
		"a new harness":   func(p *Plan) { p.Harness.State = HarnessNew },
		"another harness": func(p *Plan) { p.Harnesses = []PlanHarness{{ID: "claude-code", State: HarnessChanged}} },
		"a unit's restart": func(p *Plan) {
			p.Units = append(p.Units, UnitAction{Unit: "abox-server.service", Action: ActionRestart})
		},
		"a restart owed": func(p *Plan) { p.Units[0].Action = ActionOwed },
		"an extension":   func(p *Plan) { p.Extensions = []ext.Change{{ID: "mise", Action: ext.ActionInstall}} },
	} {
		p := none()
		change(p)
		if !p.Deploys() {
			t.Errorf("%s: deploys nothing", name)
		}
	}
}
