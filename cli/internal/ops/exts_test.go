package ops

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
)

// The extension operations with the shipped catalog; the box's steps are a fake, as in config_test.go.

func (w *credWorld) extensions() string {
	w.t.Helper()
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, "extensions"))))
}

func (w *credWorld) installed(state string) {
	w.t.Helper()
	if err := os.WriteFile(w.d.P.Instance, []byte(`{"schema":"abox/instance@1","schema_version":1,"extensions":{`+state+"}}\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *credWorld) entry(id string) ExtEntry {
	w.t.Helper()
	a, line := w.ask("ext.list", `null`)
	if !a.OK {
		w.t.Fatalf("%s", line)
	}
	for _, x := range a.Result.(*ExtList).Extensions {
		if x.ID == id {
			return x
		}
	}
	w.t.Fatalf("ext.list has no %s: %s", id, line)
	return ExtEntry{}
}

func TestAnExtensionIsAddedAndRemoved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	f := (&fakeApply{}).on(w)
	w.installed("")
	a, line := w.ask("ext.list", `null`)
	if l := a.Result.(*ExtList); !a.OK || l.File != w.adminFile() || len(l.Extensions) != 6 {
		t.Fatalf("%s", line)
	}
	if x := w.entry("hindsight"); x.Options["llm"].Type != "object" || x.Config != nil || x.Configured == nil || *x.Configured ||
		len(x.Requires) != 1 {
		t.Errorf("hindsight: %+v", x)
	}

	p := w.plan("ext.add", `{"id":"mise","step":"plan"}`)
	if w.adminText() != adminBefore || len(f.sources) != 0 || len(p.Plan.Diff) == 0 {
		t.Fatalf("the plan wrote, or shows nothing: %+v", p.Plan)
	}
	w.planThenApply("ext.add", `{"id":"mise"}`)
	if got := w.extensions(); got != `{"opencode":{"models":{"default":"deepseek/deepseek-flash"}},"mise":{}}` {
		t.Fatalf("ext.add: %s", got)
	}
	if x := w.entry("mise"); string(x.Config) != "{}" || !*x.Configured || x.State() != "added" {
		t.Errorf("mise after its add: %+v", x)
	}

	a, line = w.ask("ext.add", `{"id":"mise","options":{"nope":true},"step":"plan"}`)
	if !a.OK || a.Result.(*Planned).Plan.Valid || a.Result.(*Planned).Digest != "" {
		t.Errorf("an unknown option: %s", line)
	}
	for args, kind := range map[string]Kind{
		`{"id":"nope","step":"plan"}`:                                             KindBadRequest,
		`{"id":"mise","options":[1],"step":"plan"}`:                               KindBadRequest,
		`{"id":"mise","options":"x","step":"plan"}`:                               KindBadRequest,
		`{"id":"mise","step":"later"}`:                                            KindBadRequest,
		`{"id":"mise","step":"apply"}`:                                            KindBadRequest,
		`{"id":"mise","step":"apply","digest":"` + strings.Repeat("0", 64) + `"}`: KindConflict,
	} {
		if a, line := w.ask("ext.add", args); a.OK || a.Error.Kind != kind {
			t.Errorf("%s: %s", args, line)
		}
	}

	if a, line := w.ask("ext.remove", `{"id":"docker","step":"plan"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "docker is not installed" {
		t.Errorf("removing what is not there: %s", line)
	}
	w.planThenApply("ext.remove", `{"id":"mise"}`)
	if got := w.extensions(); got != `{"opencode":{"models":{"default":"deepseek/deepseek-flash"}}}` {
		t.Errorf("ext.remove: %s", got)
	}

	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Op+" "+e.Outcome+" "+allArgs(e.Args))
	}
	all := strings.Join(steps, "\n")
	for _, want := range []string{"ext.add ok id=mise step=plan", "ext.add ok id=mise step=apply", "ext.add ok id=mise options=nope step=plan",
		"ext.add refused id=nope step=plan", "ext.remove ok id=mise step=apply", "ext.remove refused id=docker step=plan"} {
		if !strings.Contains(all, want) {
			t.Errorf("the audit has no %q:\n%s", want, all)
		}
	}
}

func TestAnExtensionComesWithWhatItRequires(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	// a model Memory can use (a provider with a base URL) and a key for its provider
	admin := strings.Replace(adminBefore, `"limits": {},`,
		`"limits": {}, "providers": {"acme": {"settings": {"baseURL": "https://llm.acme.test/v1"}, "env": ["ACME_API_KEY"]}},`, 1)
	if err := os.WriteFile(w.adminFile(), []byte(admin), 0o600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(w.root, "etc", "credstore.encrypted")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "abox-provider-acme.cred"), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, line := w.ask("ext.add", `{"id":"hindsight","options":{"llm":{"provider":"acme","model":"big"}},"step":"plan"}`)
	if !a.OK {
		t.Fatalf("%s", line)
	}
	p := a.Result.(*Planned)
	if !p.Plan.Valid {
		t.Fatalf("hindsight's options are not valid: %v", p.Plan.Problems)
	}
	if !strings.Contains(strings.Join(p.Plan.Diff, "\n"), `"docker": {}`) {
		t.Errorf("the plan has no docker: %s", line)
	}
	w.planThenApply("ext.add", `{"id":"hindsight","options":{"llm":{"provider":"acme","model":"big"}}}`)
	if got := w.extensions(); !strings.Contains(got, `"docker":{}`) || !strings.Contains(got, `"hindsight":{"llm":`) {
		t.Fatalf("the extensions: %s", got)
	}
	if a, line := w.ask("ext.remove", `{"id":"docker","step":"plan"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "docker is required by hindsight. Remove that extension first" {
		t.Errorf("removing what hindsight requires: %s", line)
	}
}

// A purge is confirmed with the id typed again, and is sensitive.
func TestAnExtensionsDataArePurgedOnceItIsRemoved(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed(`"mise": {"version": "1.0.0", "options_hash": "sha256:x", "status": "installed", "v": 3, "origin": "abox"}`)
	if a, line := w.ask("ext.purge", `{"id":"mise"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "mise is installed or in the configuration. Remove it first" {
		t.Errorf("an installed one: %s", line)
	}
	w.installed("")
	a, line := w.ask("ext.purge", `{"id":"mise"}`)
	if r, _ := a.Result.(*extflow.Changed); !a.OK || r.Applied || r.Deleted != nil {
		t.Errorf("the first step: %s", line)
	}
	if a, line := w.ask("ext.purge", `{"id":"mise","confirm":"docker"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("another id: %s", line)
	}
	if a, line := w.ask("ext.purge", `{"id":"nope","confirm":"nope"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("an unknown id: %s", line)
	}
	if a, line := w.ask("ext.purge", `{"id":"mise","confirm":"mise"}`); !a.OK || !a.Result.(*extflow.Changed).Applied {
		t.Errorf("the purge: %s", line)
	}
	w.d.Actor.LoginAt = clitest.Now.Add(-FreshLogin - time.Minute)
	if a, line := w.ask("ext.purge", `{"id":"mise","confirm":"mise"}`); a.OK || a.Error.Kind != KindFreshLogin {
		t.Errorf("an old login: %s", line)
	}
	var steps []string
	for _, e := range w.audit() {
		steps = append(steps, e.Outcome+" "+allArgs(e.Args))
	}
	if !strings.Contains(strings.Join(steps, ";"), "ok confirmed=true id=mise") {
		t.Errorf("the audit: %v", steps)
	}
}

func TestExtStatus(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed("")
	if a, line := w.ask("ext.status", `{}`); !a.OK || !a.Result.(*extflow.Status).OK || len(a.Result.(*extflow.Status).Extensions) != 0 {
		t.Errorf("%s", line)
	}
	if a, line := w.ask("ext.status", `{"id":"mise"}`); !a.OK || a.Result.(*extflow.Status).Extensions[0].Installed {
		t.Errorf("%s", line)
	}
	if a, line := w.ask("ext.status", `{"id":"nope"}`); a.OK || a.Error.Kind != KindBadRequest {
		t.Errorf("%s", line)
	}
	// a remnant is listed with what it keeps, and fails no status; a purge with nothing left to delete ends it
	w.installed(`"mise": {"v": 3, "origin": "abox", "version": "1.0.0", "status": "removed", "journal": [` +
		`{"n": 1, "kind": "data-dir", "key": "~/.local/share/mise", "undo": "purge", "gen": 1}]}`)
	a, line := w.ask("ext.status", `{}`)
	if s, _ := a.Result.(*extflow.Status); !a.OK || !s.OK || len(s.Extensions) != 1 || s.Extensions[0].Installed ||
		s.Extensions[0].Status != "removed" || len(s.Extensions[0].Kept) != 1 {
		t.Errorf("the remnant: %s", line)
	}
	if a, line := w.ask("ext.purge", `{"id":"mise","confirm":"mise"}`); !a.OK || !a.Result.(*extflow.Changed).Applied {
		t.Errorf("the purge: %s", line)
	}
	if data, err := os.ReadFile(w.d.P.Instance); err != nil || strings.Contains(string(data), `"mise"`) {
		t.Errorf("the purge left the remnant: %v %s", err, data)
	}
}

// The purge checks again under the apply lock, against an apply that names the extension in between.
func TestAPurgeChecksAgainUnderTheLock(t *testing.T) {
	w := newValuesWorld(t)
	w.installed("")
	backups := filepath.Join(w.root, "var/backups/abox/mise")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	admin := w.adminText()
	purgeLocked = func() {
		named := strings.Replace(admin, `"extensions": {`, `"extensions": {"mise": {}, `, 1)
		if err := os.WriteFile(w.adminFile(), []byte(named), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { purgeLocked = func() {} }()
	if a, line := w.ask("ext.purge", `{"id":"mise","confirm":"mise"}`); a.OK || a.Error.Kind != KindRefused ||
		a.Error.Detail != "mise was installed or added to the configuration again, so nothing was deleted" {
		t.Errorf("named again under the lock: %s", line)
	}
	if _, err := os.Stat(backups); err != nil {
		t.Errorf("the purge deleted: %v", err)
	}
}

// ext.list carries each extension's icon as a data URL: root reads every tree, so the web needs no route.
func TestEachExtensionListsItsIcon(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed("")
	for _, id := range []string{"claude-code", "docker", "github", "hindsight", "mise", "opencode"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", id, "icon.png"))
		if err != nil {
			t.Fatal(err)
		}
		if got := w.entry(id).Icon; got != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(data) {
			t.Errorf("%s: %.60s…", id, got)
		}
	}
	// an outside extension's icon in a folder of its tree
	icon := largeIcon(t)
	art := filepath.Join(box.OutsideCatalog(w.d.P), "art-icon", ext.OutsideTree, "art")
	if err := os.MkdirAll(art, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(art, "icon.png"), icon, 0o644); err != nil {
		t.Fatal(err)
	}
	w.outsideExt("art-icon", `, "icon": "art/icon.png"`)
	if got := w.entry("art-icon").Icon; got != ext.IconURL(icon) {
		t.Errorf("art-icon: %.60s…", got)
	}
}

// largeIcon: a 256 × 256 PNG of 60 to 64 KiB, its first rows noise (no compression to speak of).
func largeIcon(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, ext.IconSide, ext.IconSide))
	seed := uint32(7)
	for i := range 60 * img.Stride {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = byte(seed >> 24)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if n := buf.Len(); n < 60<<10 || n > ext.IconMaxBytes || ext.IconProblem("icon.png", buf.Bytes()) != "" {
		t.Fatalf("the large icon is %d bytes: %s", n, ext.IconProblem("icon.png", buf.Bytes()))
	}
	return buf.Bytes()
}

// ext.list carries every icon, and the web reads its answer up to the op's AnswerMax: with sixteen outside
// extensions whose icons are near the cap the answer is past the web's default 1 MiB, and within the op's bound.
func TestTheListAnswersWithManyLargeIcons(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed("")
	icon := largeIcon(t)
	for i := range 16 {
		id := fmt.Sprintf("big-%02d", i)
		tree := filepath.Join(box.OutsideCatalog(w.d.P), id, ext.OutsideTree)
		if err := os.MkdirAll(tree, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tree, "icon.png"), icon, 0o644); err != nil {
			t.Fatal(err)
		}
		w.outsideExt(id, `, "icon": "icon.png"`)
	}
	a, line := w.ask("ext.list", `null`)
	if !a.OK {
		t.Fatalf("%.300s", line)
	}
	drawn := 0
	for _, x := range a.Result.(*ExtList).Extensions {
		if strings.HasPrefix(x.ID, "big-") && x.Icon == ext.IconURL(icon) {
			drawn++
		}
	}
	if drawn != 16 {
		t.Errorf("%d of the 16 icons in the list", drawn)
	}
	if max := Must("ext.list").AnswerMax; len(line) <= 1<<20 || len(line) > max {
		t.Errorf("the answer is %d bytes: want past 1 MiB (the default) and within the op's %d", len(line), max)
	}
}

// ext.list carries an installed extension's ops for the web's form: each one a person may run, with its args'
// declarations; a callback is left out, and one not installed lists none.
func TestAnInstalledExtensionListsTheOpsAPersonMayRun(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	w.installed("")
	if x := w.entry("github"); x.Ops != nil {
		t.Errorf("github not installed lists ops: %+v", x.Ops)
	}
	w.installed(`"github": {"v": 3, "origin": "abox", "version": "1.0.0", "status": "installed"}`)
	x := w.entry("github")
	byName := map[string]ExtEntryOp{}
	for _, o := range x.Ops {
		byName[o.Name] = o
	}
	if _, ok := byName["github.app_convert"]; ok || len(byName) == 0 {
		t.Fatalf("the callback is listed, or nothing is: %+v", x.Ops)
	}
	if o := byName["github.set_app"]; !o.Write || !o.Sensitive || o.Handoff || o.Args["key"].Type != "secret" ||
		o.Args["app_id"].Pattern == "" || o.Summary == "" {
		t.Errorf("set_app: %+v", o)
	}
	if o := byName["github.set_token"]; o.Args["token"].MaxLen != 512 || o.Args["use"].Type != "boolean" {
		t.Errorf("set_token: %+v", o)
	}
	if o := byName["github.app_begin"]; !o.Handoff || !o.Write {
		t.Errorf("app_begin is a hand-off: %+v", o)
	}
	if o := byName["github.use"]; !o.Write || !o.Sensitive || len(o.Args["mode"].Enum) != 2 {
		t.Errorf("use: %+v", o)
	}
	if o := byName["github.status"]; o.Write || o.Sensitive || o.Args == nil || len(o.Args) != 0 {
		t.Errorf("status: %+v", o)
	}
	if m := w.entry("mise"); m.Ops != nil {
		t.Errorf("mise declares no op: %+v", m.Ops)
	}
}

// A second harness is added beside the default: ext.add's plan of one is valid, the default stays the root
// harness, and the model asked sets the new harness's default model; a model for what is no harness, or one that is no
// model reference, is a bad request.
func TestASecondHarnessIsAddedBesideTheDefault(t *testing.T) {
	t.Parallel()
	w := newValuesWorld(t)
	(&fakeApply{}).on(w)
	w.installed("")
	for args, detail := range map[string]string{
		`{"id":"mise","model":"anthropic/claude-sonnet-5-5","step":"plan"}`: "model is for a harness (" +
			strings.Join(box.HarnessIDs(), " or ") + "), and mise is not one",
		`{"id":"claude-code","model":"sonnet","step":"plan"}`: "model is provider/model or provider/model#variant",
	} {
		if a, line := w.ask("ext.add", args); a.OK || a.Error.Kind != KindBadRequest || a.Error.Detail != detail {
			t.Errorf("%s: %s", args, line)
		}
	}
	if w.adminText() != adminBefore {
		t.Fatalf("refused, yet the config is\n%s", w.adminText())
	}
	w.planThenApply("ext.add", `{"id":"claude-code","model":"anthropic/claude-sonnet-5-5"}`)
	doc, err := box.ParseDoc([]byte(w.adminText()))
	if err != nil {
		t.Fatal(err)
	}
	c := box.ConfigFrom(doc)
	if c.Harness != "opencode" || c.Models.Default != "deepseek/deepseek-flash" ||
		c.ForHarness("claude-code").Models.Default != "anthropic/claude-sonnet-5-5" {
		t.Errorf("after the add:\n%s", w.adminText())
	}
}

// ext.add's plan looks a harness's model up on that harness's catalog, as the CLI's --model does: one it
// lacks is a warning, with how to set another, and the model is kept (the plan stays valid).
func TestTheAddsPlanLooksTheModelUpOnItsCatalog(t *testing.T) {
	t.Parallel()
	w := newModelWorld(t)
	(&fakeApply{}).on(w)
	clitest.WithHarness(t, w.root, "claude-code")
	w.h.Runner.CatalogServes("", "claude-code")
	p := w.plan("ext.add", `{"id":"claude-code","model":"anthropic/claude-nope","step":"plan"}`)
	if len(p.Warnings) != 1 || !strings.HasPrefix(p.Warnings[0], "model claude-nope was not found for provider anthropic") ||
		!strings.HasSuffix(p.Warnings[0], ". It is set anyway; set another with abox model set --harness claude-code default PROVIDER/MODEL") {
		t.Errorf("a model the catalog lacks: %q", p.Warnings)
	}
	if p := w.plan("ext.add", `{"id":"claude-code","model":"anthropic/claude-sonnet-5-5","step":"plan"}`); len(p.Warnings) != 0 {
		t.Errorf("a model on the catalog: %q", p.Warnings)
	}
	if p := w.plan("ext.add", `{"id":"claude-code","step":"plan"}`); len(p.Warnings) != 0 {
		t.Errorf("no model: %q", p.Warnings)
	}
	// the model the options give (the web's add, the Review's options form), or --set's
	lacks := func(p *Planned) bool {
		return len(p.Warnings) == 1 && strings.HasPrefix(p.Warnings[0], "model claude-nope was not found for provider anthropic")
	}
	if p := w.plan("ext.add", `{"id":"claude-code","options":{"models":{"default":"anthropic/claude-nope"}},"step":"plan"}`); !lacks(p) {
		t.Errorf("the options' model the catalog lacks: %q", p.Warnings)
	}
	if p := w.plan("ext.add", `{"id":"claude-code","options":{"models":{"default":"anthropic/claude-sonnet-5-5"}},"step":"plan"}`); len(p.Warnings) != 0 {
		t.Errorf("the options' model on the catalog: %q", p.Warnings)
	}
	res, err := extAdd(context.Background(), w.d, ExtAddArgs{ID: "claude-code", Step: "plan", Set: []string{"models.default=anthropic/claude-nope"}})
	if p, ok := res.(*Planned); err != nil || !ok || !lacks(p) {
		t.Errorf("--set's model the catalog lacks: %v %+v", err, res)
	}
}

func TestTheModelSetGivesIsItsDefault(t *testing.T) {
	t.Parallel()
	for set, want := range map[string]string{"models.default=a/b": "a/b", "port=1,models.default=c/d": "c/d", "models.roles.x=a/b": "",
		"": ""} {
		if got := SetModel(strings.Split(set, ",")); got != want {
			t.Errorf("%s: %q", set, got)
		}
	}
	for options, want := range map[string]string{`{"models":{"default":"a/b"}}`: "a/b", `{"models":{}}`: "", `{"models":3}`: "",
		`null`: "", ``: ""} {
		if got := optionsModel(json.RawMessage(options)); got != want {
			t.Errorf("%s: %q", options, got)
		}
	}
}
