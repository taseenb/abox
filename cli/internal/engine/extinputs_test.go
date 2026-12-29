package engine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A started unit restarts when its inputs change (text, the extension's digest, its credentials' ciphertext); after a
// converge starts units, the health endpoint is waited for.

const svcUnit = "abox-svc.service"

func svcTree(extra string) map[string][]byte {
	return map[string][]byte{"extension.json": []byte(`{"id": "svc", "version": "1.0.0", "name": "Svc", "description": "d",
  "options": {"port": {"type": "number", "format": "port", "default": 18765, "description": "Its port."}},
  "credentials": {"svc_key": {"generate": "hex32"}},
  "data": {"dirs": ["/var/lib/svc"]},
  "services": {"svc": {"run": ["/bin/svc", "--port", "{{options.port}}"], "credentials": ["svc_key"]}}` + extra + `}`)}
}

func svcTimeout(n int, extra string) map[string][]byte {
	tree := svcTree(extra)
	tree["extension.json"] = bytes.Replace(tree["extension.json"], []byte(`"credentials": ["svc_key"]}`),
		fmt.Appendf(nil, `"credentials": ["svc_key"], "timeout": %d}`, n), 1)
	return tree
}

const svcConfig = `{"extensions": {"svc": {}}}`

const svcProvides = `, "provides": {"trigger@1": {"service": "svc"}}`

func svcHealth(w *extWorld) string {
	return "GET /health on " + w.root + ext.SvcSocket("svc", "trigger@1")
}

func svcWorld(t *testing.T) (*extWorld, ext.Desired) {
	t.Helper()
	w := newExtWorld(t)
	w.addOutside("svc", svcTree(""))
	d := w.desired(svcConfig)
	w.mustApply(d)
	if inputs := w.state()["svc"].Inputs; len(inputs) != 1 || !strings.HasPrefix(inputs[svcUnit], "sha256:") {
		t.Fatalf("the recorded inputs: %v", inputs)
	}
	if !strings.Contains(w.read(filepath.Join(w.p.Systemd, svcUnit)), "LoadCredentialEncrypted=svc_key:") {
		t.Fatalf("the unit loads no credential:\n%s", w.read(filepath.Join(w.p.Systemd, svcUnit)))
	}
	return w, d
}

func (w *extWorld) reseal() {
	w.t.Helper()
	if err := os.WriteFile(w.e.B.Store.File("svc_key"), []byte("sealed again\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *extWorld) applied(d ext.Desired) []string {
	w.t.Helper()
	before := len(w.run.Calls())
	w.mustApply(d)
	return w.run.Calls()[before:]
}

func TestAReSealedCredentialRestartsItsUnit(t *testing.T) {
	w, d := svcWorld(t)
	text := w.read(filepath.Join(w.p.Systemd, svcUnit))
	w.reseal()
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate || changes[0].Why != "its inputs changed" ||
		!slices.Contains(changes[0].Lines, "~ unit "+svcUnit+" (its inputs changed)") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	if calls := w.applied(d); !slices.Contains(calls, "systemctl restart "+svcUnit) {
		t.Errorf("not restarted: %q", calls)
	}
	if w.read(filepath.Join(w.p.Systemd, svcUnit)) != text {
		t.Errorf("the unit's text changed: the credential alone must restart it")
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Errorf("the inputs were not recorded: %+v %v", changes, err)
	}
}

func TestANewReleaseOfTheExtensionRestartsItsUnit(t *testing.T) {
	w, d := svcWorld(t)
	tree := svcTree("")
	tree["bin/helper"] = []byte("#!/bin/sh\n") // the unit's text stays: only the extension's digest moves
	w.addOutside("svc", tree)
	changes, err := w.e.Plan(d)
	if err != nil || len(changes) != 1 || changes[0].Why != "its files changed" {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	if calls := w.applied(d); !slices.Contains(calls, "systemctl restart "+svcUnit) {
		t.Errorf("not restarted: %q", calls)
	}
}

func TestAConvergeWithTheSameInputsDoesNotRestart(t *testing.T) {
	w, d := svcWorld(t)
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	if err := w.e.update("svc", func(inst *ext.Installed) { inst.Status = ext.StatusFailed }); err != nil {
		t.Fatal(err)
	}
	calls := w.applied(d) // converges again ("the last apply failed"), nothing it runs with changed
	if !slices.Contains(calls, "systemctl start "+svcUnit) || slices.Contains(calls, "systemctl restart "+svcUnit) {
		t.Errorf("calls: %q", calls)
	}
}

func TestARecordWithoutInputsRecordsThemWithoutARestart(t *testing.T) {
	w, d := svcWorld(t)
	if err := w.e.update("svc", func(inst *ext.Installed) { inst.Inputs, inst.Status = nil, ext.StatusFailed }); err != nil {
		t.Fatal(err)
	}
	w.reseal()
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 1 || strings.Contains(changes[0].Why, "inputs") {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	if calls := w.applied(d); slices.Contains(calls, "systemctl restart "+svcUnit) {
		t.Errorf("restarted: %q", calls)
	}
	if len(w.state()["svc"].Inputs) != 1 {
		t.Errorf("not recorded: %+v", w.state()["svc"])
	}
}

func TestAPlanSaysTheInputsChangedAndMakesNoFolder(t *testing.T) {
	w, d := svcWorld(t)
	data := filepath.Join(w.root, "var/lib/svc")
	if err := os.RemoveAll(data); err != nil {
		t.Fatal(err)
	}
	w.reseal()
	cfg, err := box.ParseDoc([]byte(svcConfig))
	if err != nil {
		t.Fatal(err)
	}
	changes, problems := w.e.PlanChanges(box.ConfigFrom(cfg)) // the dry run's plan
	if problems != nil || len(changes) != 1 || !slices.Contains(changes[0].Lines, "~ unit "+svcUnit+" (its inputs changed)") {
		t.Fatalf("plan: %+v %q", changes, problems)
	}
	var out []string
	ext.Write(changes, func(l string) { out = append(out, l) })
	if !slices.Contains(out, "    ~ update svc 1.0.0 (its inputs changed)") {
		t.Errorf("the plan's lines: %q", out)
	}
	if _, err := os.Lstat(data); err == nil {
		t.Errorf("the plan made %s", data)
	}
	w.mustApply(d)
	if info, err := os.Stat(data); err != nil || !info.IsDir() {
		t.Errorf("the apply did not lay %s down again: %v", data, err)
	}
}

// A host change is drift: the plan says svc's inputs changed, the apply restarts once and records them, the next plan
// has nothing to do.
func TestAHostChangeRestartsTheUnitOnceAndRecordsItsInputs(t *testing.T) {
	w, d := svcWorld(t)
	unit := filepath.Join(w.p.Systemd, svcUnit)
	text, was := w.read(unit), w.state()["svc"].Inputs[svcUnit]
	writeTestFile(t, w.p.Instance, strings.ReplaceAll(w.read(w.p.Instance), w.root+"/home/tester", w.root+"/home/admin"), 0o644)
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 1 || changes[0].Why != "its inputs changed" {
		t.Fatalf("plan: %+v %v", changes, err)
	}
	if calls := w.applied(d); !slices.Contains(calls, "systemctl restart "+svcUnit) || slices.Contains(calls, "systemctl try-restart "+svcUnit) {
		t.Fatalf("not restarted once: %q", calls)
	}
	if got := w.read(unit); got == text || !strings.Contains(got, " -"+w.root+"/home/admin\n") || w.state()["svc"].Inputs[svcUnit] == was {
		t.Fatalf("the sandbox or the inputs did not move: %v\n%s", w.state()["svc"].Inputs, got)
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Errorf("plan: %+v %v", changes, err)
	}
	if calls := w.applied(d); len(calls) != 0 {
		t.Errorf("a second apply ran %q", calls)
	}
}

type fakeTime struct {
	now   time.Time
	slept []time.Duration
}

func (f *fakeTime) use(w *extWorld) {
	f.now = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	w.e.S.Now = func() time.Time { return f.now }
	w.e.Sleep = func(d time.Duration) { f.slept = append(f.slept, d); f.now = f.now.Add(d) }
}

func TestAHealthTimeoutFailsWithTheURLAndTheJournal(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", svcTimeout(6, svcProvides))
	clock := &fakeTime{}
	clock.use(w)
	asked := 0
	w.onHealth = func(sys.Cmd) sys.Result { asked++; return sys.Result{Stdout: []byte("503\n")} }
	w.run.On("journalctl", "-u", svcUnit).Prints("svc: starting\nsvc: cannot open the database\n")
	err := w.e.Apply(w.desired(svcConfig))
	if err == nil {
		t.Fatal("the apply passed")
	}
	for _, want := range []string{"extension svc: " + svcHealth(w) + " did not answer within 6 seconds (HTTP 503)",
		"journalctl -u " + svcUnit + " (the last 40 lines):\n    svc: starting\n    svc: cannot open the database"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q:\n%v", want, err)
		}
	}
	if !w.run.Called("journalctl -u " + svcUnit + " -n 40 --no-pager") {
		t.Errorf("calls: %q", w.run.Calls())
	}
	if asked != 4 || !slices.Equal(clock.slept, []time.Duration{2 * time.Second, 2 * time.Second, 2 * time.Second}) {
		t.Errorf("asked %d times, slept %v", asked, clock.slept)
	}
	if inst := w.state()["svc"]; inst.Status != ext.StatusFailed {
		t.Errorf("the record: %+v", inst)
	}
	if changes, err := w.e.Plan(w.desired(svcConfig)); err != nil || len(changes) != 1 || !strings.Contains(changes[0].Why, "the last apply failed") {
		t.Errorf("plan: %+v %v", changes, err)
	}
}

func TestAHealthyAnswerWithinTheTimeoutPasses(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", svcTree(svcProvides))
	clock := &fakeTime{}
	clock.use(w)
	var urls []string
	w.onHealth = func(c sys.Cmd) sys.Result {
		if urls = append(urls, c.Args[1]); len(urls) < 3 {
			return sys.Result{ExitCode: 7} // no answer yet
		}
		return sys.Result{Stdout: []byte("200\n")}
	}
	w.mustApply(w.desired(svcConfig))
	if len(urls) != 3 || urls[0] != "unix:"+w.root+ext.SvcSocket("svc", "trigger@1")+":/health" || len(clock.slept) != 2 {
		t.Errorf("asked %q, slept %v", urls, clock.slept)
	}
	if !strings.Contains(w.out.String(), "waiting for "+svcHealth(w)+" to answer (up to 60 seconds)") {
		t.Errorf("output:\n%s", w.text())
	}
	if inst := w.state()["svc"]; inst.Status != ext.StatusInstalled {
		t.Errorf("the record: %+v", inst)
	}
}

// The wait asks every provided contract within its service's timeout: one answering does not end the wait for another.
func TestTheHealthWaitAsksEveryProvidedContract(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", svcTimeout(6, `, "provides": {"trigger@1": {"service": "svc"}, "repo-host@1": {"service": "svc"}}`))
	clock := &fakeTime{}
	clock.use(w)
	answers := "unix:" + w.root + ext.SvcSocket("svc", "repo-host@1") + ":/health"
	var urls []string
	w.onHealth = func(c sys.Cmd) sys.Result {
		if urls = append(urls, c.Args[1]); c.Args[1] == answers {
			return sys.Result{Stdout: []byte("200\n")}
		}
		return sys.Result{Stdout: []byte("503\n")}
	}
	err := w.e.Apply(w.desired(svcConfig))
	trigger := "GET /health on " + w.root + ext.SvcSocket("svc", "trigger@1")
	if err == nil || !strings.Contains(err.Error(), "extension svc: "+trigger+" did not answer within 6 seconds (HTTP 503)") {
		t.Fatalf("the apply: %v", err)
	}
	held := "unix:" + w.root + ext.SvcSocket("svc", "trigger@1") + ":/health"
	if !slices.Equal(urls, []string{answers, held, held, held, held}) || len(clock.slept) != 3 {
		t.Errorf("asked %q, slept %v", urls, clock.slept)
	}
}

// A provider handed systemd's socket never makes its own endpoint: the apply asks the socket systemd holds.
func TestTheHealthWaitAsksTheSocketSystemdHolds(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", svcTimeout(4, svcProvides))
	clock := &fakeTime{}
	clock.use(w)
	held := "unix:" + w.root + ext.SvcSocket("svc", "trigger@1") + ":/health"
	var urls []string
	w.onHealth = func(c sys.Cmd) sys.Result {
		if urls = append(urls, c.Args[1]); c.Args[1] != held {
			return sys.Result{ExitCode: 7} // the provider's own endpoint: never made
		}
		return sys.Result{Stdout: []byte("200\n")}
	}
	w.mustApply(w.desired(svcConfig))
	if !slices.Equal(urls, []string{held}) || len(clock.slept) != 0 {
		t.Errorf("asked %q, slept %v", urls, clock.slept)
	}
	if inst := w.state()["svc"]; inst.Status != ext.StatusInstalled {
		t.Errorf("the record: %+v", inst)
	}
}

// A URL provider: the wait asks GET URL/health on the options' port, and no socket unit is rendered.
func TestTheHealthWaitAsksAURLProvidersURL(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", map[string][]byte{"extension.json": []byte(`{"id": "svc", "version": "1.0.0", "name": "Svc", "description": "d",
  "options": {"port": {"type": "number", "format": "port", "default": 18765, "description": "Its port."}},
  "services": {"svc": {"run": ["/bin/svc", "--port", "{{options.port}}"], "type": "oneshot", "timeout": 6}},
  "provides": {"memory@1": {"service": "svc", "url": "http://127.0.0.1:{{options.port}}"}}}`)})
	clock := &fakeTime{}
	clock.use(w)
	var urls []string
	w.onHealth = func(c sys.Cmd) sys.Result {
		if urls = append(urls, c.Args[1]); len(urls) < 2 {
			return sys.Result{Stdout: []byte("503\n")}
		}
		return sys.Result{Stdout: []byte("200\n")}
	}
	w.mustApply(w.desired(`{"extensions": {"svc": {"port": 18766}}}`))
	if !slices.Equal(urls, []string{"http://127.0.0.1:18766/health", "http://127.0.0.1:18766/health"}) || len(clock.slept) != 1 {
		t.Errorf("asked %q, slept %v", urls, clock.slept)
	}
	if !strings.Contains(w.out.String(), "waiting for GET http://127.0.0.1:18766/health to answer (up to 6 seconds)") {
		t.Errorf("output:\n%s", w.text())
	}
	if _, err := os.Stat(filepath.Join(w.p.Systemd, "abox-svc-memory-1.socket")); err == nil {
		t.Error("a URL provider got a socket unit")
	}
	if inst := w.state()["svc"]; inst.Status != ext.StatusInstalled {
		t.Errorf("the record: %+v", inst)
	}
}

// A supplied credential: the converge seals none and the unit starts without it; once sealed, the next converge
// rewrites and restarts only that service; `ext remove` keeps it, `ext purge` takes it.
func TestASuppliedCredentialSealedLaterRestartsItsUnit(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", map[string][]byte{"extension.json": []byte(`{"id": "svc", "version": "1.0.0", "name": "Svc",
  "description": "d", "credentials": {"svc_token": {"supplied": true}},
  "services": {"svc": {"run": ["/bin/svc"], "credentials": ["svc_token"]}}}`)})
	d := w.desired(svcConfig)
	w.mustApply(d)
	unit := filepath.Join(w.p.Systemd, svcUnit)
	if w.e.B.Store.Has("svc_token") || strings.Contains(w.read(unit), "LoadCredentialEncrypted=") {
		t.Fatalf("a supplied credential was generated, or loaded before it is sealed:\n%s", w.read(unit))
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Fatalf("plan before the seal: %+v %v", changes, err)
	}
	if err := os.MkdirAll(w.p.Credstore, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.e.B.Store.File("svc_token"), []byte("sealed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 1 || changes[0].Action != ext.ActionUpdate {
		t.Fatalf("plan after the seal: %+v %v", changes, err)
	}
	if calls := w.applied(d); !slices.Contains(calls, "systemctl restart "+svcUnit) {
		t.Errorf("not restarted: %q", calls)
	}
	if !strings.Contains(w.read(unit), "LoadCredentialEncrypted=svc_token:"+w.e.B.Store.File("svc_token")+"\n") {
		t.Errorf("the sealed credential is not loaded:\n%s", w.read(unit))
	}
	if changes, err := w.e.Plan(d); err != nil || len(changes) != 0 {
		t.Errorf("the converge did not record what it started with: %+v %v", changes, err)
	}
	w.mustApply(w.desired(`{"extensions": {}}`))
	if !w.e.B.Store.Has("svc_token") {
		t.Error("ext remove took the supplied credential")
	}
}

// A credential-less provider answering 401 {kind: "auth"} counts as up with a warning and its hint; a 401 of another
// kind still fails.
func TestAProviderWithoutItsCredentialPassesTheWaitWithItsHint(t *testing.T) {
	w := newExtWorld(t)
	w.addOutside("svc", svcTimeout(6, svcProvides))
	clock := &fakeTime{}
	clock.use(w)
	w.onHealth = func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(`401
{"error": "no token is sealed", "kind": "auth", "hint": "sudo abox auth set svc_token"}`)}
	}
	w.mustApply(w.desired(svcConfig))
	if len(clock.slept) != 0 {
		t.Errorf("slept %v", clock.slept)
	}
	if want := "<ROOT>/run/abox-svc/trigger-1/svc.sock answers, no working credential: sudo abox auth set svc_token"; !strings.Contains(w.text(), want) {
		t.Errorf("the output lacks %q:\n%s", want, w.text())
	}
	if inst := w.state()["svc"]; inst.Status != ext.StatusInstalled {
		t.Errorf("the record: %+v", inst)
	}
	w2 := newExtWorld(t)
	w2.addOutside("svc", svcTimeout(2, svcProvides))
	(&fakeTime{}).use(w2)
	w2.onHealth = func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte("401\n{\"error\": \"x\", \"kind\": \"refused\"}")}
	}
	if err := w2.e.Apply(w2.desired(svcConfig)); err == nil || !strings.Contains(err.Error(), "(HTTP 401)") {
		t.Errorf("a 401 of another kind: %v", err)
	}
}

// A provider that serves while its host does not answer, or limits it, is a warning after a few such answers in a row:
// the wait does not last its whole timeout. A service that stops answering, a bare 503 and a refusal still fail.
func TestAProviderWhoseHostIsAwayPassesTheWaitWithAWarning(t *testing.T) {
	const transient = `503
{"error": "no answer from GitHub", "kind": "transient", "hint": "Check the network."}`
	const rate = `429
{"error": "API rate limit exceeded.", "kind": "rate"}`
	for _, c := range []struct {
		name    string
		answers []string // the last one repeats
		timeout int
		asked   int
		warns   string // "" fails the apply, with fails
		fails   string
	}{
		{"transient", []string{transient}, 60, 3, "answers, but its host is not available: no answer from GitHub. To check it later, run sudo abox doctor", ""},
		{"rate", []string{rate}, 60, 3, "answers, but its host is not available: API rate limit exceeded. To check it later, run sudo abox doctor", ""},
		{"at the end of a short wait", []string{transient}, 2, 2, "answers, but its host is not available: no answer from GitHub.", ""},
		{"it answers after all", []string{transient, transient, "200\n"}, 60, 3, "-", ""},
		{"not in a row", []string{transient, transient, "503\n", transient, "503\n"}, 10, 6, "", "(HTTP 503)"},
		{"a bare 503", []string{"503\n"}, 4, 3, "", "(HTTP 503)"},
		{"another status", []string{"500\n{\"error\": \"x\", \"kind\": \"rate\"}"}, 4, 3, "", "(HTTP 500)"},
		{"refused", []string{"403\n{\"error\": \"x\", \"kind\": \"refused\"}"}, 4, 3, "", "(HTTP 403)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newExtWorld(t)
			w.addOutside("svc", svcTimeout(c.timeout, svcProvides))
			(&fakeTime{}).use(w)
			asked := 0
			w.onHealth = func(sys.Cmd) sys.Result {
				asked++
				return sys.Result{Stdout: []byte(c.answers[min(asked, len(c.answers))-1])}
			}
			err := w.e.Apply(w.desired(svcConfig))
			if asked != c.asked {
				t.Errorf("asked %d times, want %d", asked, c.asked)
			}
			if c.warns == "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) {
					t.Fatalf("the apply: %v", err)
				}
				return
			}
			if err != nil || w.state()["svc"].Status != ext.StatusInstalled {
				t.Fatalf("the apply: %v, the record %+v", err, w.state()["svc"])
			}
			if warned := strings.Contains(w.err.String(), c.warns); warned != (c.warns != "-") || c.warns == "-" && strings.Contains(w.text(), HostAway) {
				t.Errorf("said:\n%s", w.text())
			}
		})
	}
}
