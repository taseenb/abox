package diag

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"github.com/taseenb/abox/cli/internal/testkey"
)

type phase2World struct {
	*doctorWorld
	enabled  map[string]string // `systemctl is-enabled UNIT`'s word: "enabled" unless a test says otherwise
	inactive map[string]bool   // the units `systemctl is-active --quiet` fails for
	healthz  string            // what /healthz answers ("" is no answer)

	mark        int    // the calls before this many are a test's setup, not the run's (fixCalls, restarts)
	socketState string // abox-web.socket's ActiveState ("" is active); it listens where its unit files say

	firewall     string // what `nft list table inet abox` prints
	firewallExit int
}

const unitTelemetry = "Environment=DO_NOT_TRACK=1\nEnvironment=DISABLE_TELEMETRY=1\nEnvironment=DISABLE_ERROR_REPORTING=1\n" +
	"Environment=OTEL_SDK_DISABLED=true\nEnvironment=OPENCODE_DISABLE_AUTOUPDATE=1\nEnvironment=OPENCODE_DISABLE_PROJECT_CONFIG=1\n"

const memoryInstalled = `,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","status":"installed"},` +
	`"hindsight":{"v":3,"origin":"abox","version":"1.0.0","status":"installed",` +
	`"journal":[{"n":1,"kind":"plugin","key":"hindsight-claude-code","data":{"sha256":"aaaa","dir":"~/.hindsight/claude-code"},"undo":"remove","gen":1},` +
	`{"n":2,"kind":"plugin","key":"hindsight-opencode2","data":{"sha256":"aaaa","dir":"~/.hindsight/coding-agents"},"undo":"remove","gen":1},` +
	`{"n":3,"kind":"unit","key":"abox-hindsight.service","undo":"remove","gen":1}]}}`

// githubInstalled: the github extension's record, as every recorded box has it.
const githubInstalled = `"github":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","journal":[` +
	`{"n":1,"kind":"unit","key":"abox-github-trigger-1.socket","undo":"remove","gen":1},` +
	`{"n":2,"kind":"unit","key":"abox-github-repo-host-1.socket","undo":"remove","gen":1},` +
	`{"n":3,"kind":"unit","key":"abox-github.service","undo":"remove","gen":1}]}` +
	`,"opencode":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","journal":[` +
	`{"n":1,"kind":"unit","key":"abox-opencode-agent-harness-1.socket","undo":"remove","gen":1},` +
	`{"n":2,"kind":"unit","key":"abox-opencode.service","undo":"remove","gen":1}]}`

// boxInstalled: the recorded boxes' extensions, Docker, Memory and github (recordedWorlds).
var boxInstalled = strings.TrimSuffix(memoryInstalled, "}") + "," + githubInstalled + "}"

func newPhase2World(t *testing.T) *phase2World {
	t.Helper()
	w := &phase2World{doctorWorld: newDoctorWorld(t), enabled: map[string]string{}, inactive: map[string]bool{}}
	w.write("etc/systemd/system/abox-opencode.service", "[Service]\n"+unitTelemetry+"Environment=ABOX_HARNESS_PORT=49380\n", 0o644)
	w.write("etc/systemd/system/abox-agentd.service", "[Service]\n"+unitTelemetry+"Environment=OPENCODE_DISABLE_MODELS_FETCH=1\n", 0o644)
	w.write("etc/systemd/system/abox-web.service", "[Service]\n"+unitTelemetry+"Environment=ABOX_WEB_PORT=49381\nIPAddressDeny=any\n", 0o644)
	w.write("etc/systemd/system/abox-web.socket", "[Socket]\nListenStream=127.0.0.1:49381\n", 0o644)
	w.write("etc/systemd/system/abox-hindsight.service", "[Service]\n", 0o644)
	w.write("etc/systemd/system/abox-workspace.socket", "[Socket]\n", 0o644)
	w.write("etc/systemd/system/abox-workspace@.service", "[Service]\n", 0o644)
	w.write("etc/systemd/system/abox-admin.socket", "[Socket]\n", 0o644)
	w.write("etc/systemd/system/abox-admin@.service", "[Service]\nMemoryMax=640M\n", 0o644)
	w.write("etc/systemd/system/abox-agentd.socket", "[Socket]\n", 0o644)
	w.write("etc/systemd/system/"+box.ControlSocketUnit, "[Socket]\n", 0o644)
	w.write("etc/systemd/system/"+box.ExtSliceUnit, "[Slice]\nCPUWeight=50\n", 0o644)
	w.write("etc/systemd/system/"+box.FirewallUnit, "[Service]\nExecStart=nft -D \""+box.FirewallHeld(heldIDs)+"\"\n", 0o644)
	w.write("opt/abox/config/firewall.nft", shippedFirewall(t), 0o644)
	w.run.On("nft", "list", "table", "inet", "abox").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(w.firewall), ExitCode: w.firewallExit}
	})
	w.firewall = loadedFirewall(t, heldIDs)
	w.write("opt/abox/web/index.html", "<!doctype html>\n", 0o644)
	w.write("etc/abox/STANDBY", "", 0o644)
	w.writeManifest(boxInstalled)
	w.renderHarness()
	for _, dir := range []string{"etc/abox/web/grants", "home/abox/.local/state/abox/trails"} {
		if err := os.MkdirAll(filepath.Join(w.root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(w.root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	w.run.On("systemctl", "show", "-p", "ActiveState", "-p", "Listen", box.WebSocketUnit).Responds(func(sys.Cmd) sys.Result {
		state := w.socketState
		if state == "" {
			state = "active"
		}
		out := "ActiveState=" + state + "\n"
		for _, l := range box.ListenStreams(box.UnitFiles(sys.OSFS{}, filepath.Join(w.p.Systemd, box.WebSocketUnit))) {
			out += "Listen=" + l + " (Stream)\n"
		}
		return sys.Result{Stdout: []byte(out)}
	})
	w.run.On("systemctl", "show", "-p", "ActiveState", "-p", "UnitFileState").Responds(func(c sys.Cmd) sys.Result {
		return systest.ShowStates(c, func(unit string) (string, string) {
			active, enabled := "active", w.enabled[unit]
			if w.inactive[unit] {
				active = "inactive"
			}
			if enabled == "" {
				enabled = "enabled"
			}
			return active, enabled
		})
	})
	w.run.On("systemctl", "is-enabled", "--quiet").Responds(func(c sys.Cmd) sys.Result {
		if word := w.enabled[c.Args[2]]; word == "" || word == "enabled" {
			return sys.Result{}
		}
		return sys.Result{ExitCode: 1}
	})
	w.run.On("systemctl", "is-enabled").Responds(func(c sys.Cmd) sys.Result {
		word := w.enabled[c.Args[1]]
		if word == "" {
			word = "enabled"
		}
		// systemd 259 exits 0 for a static unit: only the word tells
		code := 0
		if word != "enabled" && word != "static" {
			code = 1
		}
		return sys.Result{Stdout: []byte(word + "\n"), ExitCode: code}
	})
	w.run.On("systemctl", "is-active", "--quiet").Responds(func(c sys.Cmd) sys.Result {
		if w.inactive[c.Args[2]] {
			return sys.Result{ExitCode: 3}
		}
		return sys.Result{}
	})
	// the word (an extension's declared unit check), as tests/stubs/systemctl answers it
	w.run.On("systemctl", "is-active").Responds(func(c sys.Cmd) sys.Result {
		if w.inactive[c.Args[1]] {
			return sys.Result{Stdout: []byte("inactive\n"), ExitCode: 3}
		}
		return sys.Result{Stdout: []byte("active\n")}
	})
	w.run.On(sys.StubHTTPProgram).Responds(func(c sys.Cmd) sys.Result {
		switch {
		case strings.HasSuffix(c.Args[1], "/healthz"):
			if w.healthz == "" {
				return sys.Result{ExitCode: 7}
			}
			return sys.Result{Stdout: []byte("200\n" + w.healthz)}
		default:
			// an unknown URL answers 200 with no body, as tests/stubs/abox-test-http does (an extension's health)
			return sys.Result{Stdout: []byte("200\n")}
		}
	})
	return w
}

func (w *doctorWorld) touch(path string, age time.Duration) {
	w.t.Helper()
	mtime := w.sess.Now().Add(-age)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		w.t.Fatal(err)
	}
}

func (w *doctorWorld) rel(path string) string {
	w.t.Helper()
	rel, err := filepath.Rel(w.root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		w.t.Fatalf("%s is not under the world's root", path)
	}
	return rel
}

// only runs fn alone on the world's doctor: its checks.
func (w *phase2World) only(fn func(*Doctor)) []Check {
	w.d.report = Checkup{}
	fn(w.d)
	return w.d.report.Checks
}

func (w *phase2World) status(doc string) {
	w.t.Helper()
	_ = os.Remove(w.p.Paused)
	w.write("home/abox/.local/state/abox/status.json", doc+"\n", 0o600)
}

func (w *phase2World) ago(minutes int) string {
	return w.sess.Now().Add(-time.Duration(minutes) * time.Minute).UTC().Format("2006-01-02T15:04:05Z")
}

const livePort = "55017"

func (w *phase2World) live(probeOut string, probeExit int) {
	w.t.Helper()
	w.env["ABOX_TEST_SERVER_LIVE"] = "1"
	w.write("etc/systemd/system/abox-opencode.service", "[Service]\n"+unitTelemetry, 0o644)
	w.serverProbe = func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(probeOut), ExitCode: probeExit} }
	w.newDoctor()
}

type doctorGroup struct {
	name  string
	names map[string]bool
	run   func(d *Doctor)
}

var phase2Group = doctorGroup{
	name: "phase2",
	names: map[string]bool{
		"packaged units": true, "extension docker": true, "extension github": true, "extension hindsight": true, "extension opencode": true, "core opencode": true, "core web": true,
		"core agentd": true, "core cli": true, "unit files": true,
		"units enabled": true, "units active": true, "workspace helper": true, "admin helper": true, "backup": true, "OpenCode server": true,
		"OpenCode port": true, "OpenCode model": true, "OpenCode role models": true, "web UI": true, "web UI files": true,
		"web port": true, "web credentials": true, "web sandbox": true, "web grants": true, "web bind": true, "trails": true,
		"trail errors": true, "agentd": true, "heartbeat": true, "progress": true, "repo host": true,
		"budget": true, "unpriced model": true, "capacity": true,
	},
	run: (*Doctor).runPhase2,
}

var checkLine = regexp.MustCompile(`^  \[(ok|warn|plan|fail)\] +(.*?)(?: — (.*))?$`)

func recordedLines(t *testing.T, world string, g doctorGroup) []string {
	t.Helper()
	var lines []string
	in := false
	for _, line := range strings.Split(clitest.Replayed(t, "diag", "doctor/"+world, "stdout"), "\n") {
		m := checkLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if g.names[m[2]] {
			in = true
		} else if in {
			break
		}
		if in {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		t.Fatalf("%s: no %s lines recorded", world, g.name)
	}
	return lines
}

func (w *phase2World) listen(ss string) { clitest.WriteSockets(w.t, w.root, ss) }

func noCall(t *testing.T, w *doctorWorld, name string) {
	t.Helper()
	for _, c := range w.run.Calls() {
		if c == name || strings.HasPrefix(c, name+" ") {
			t.Errorf("%s ran: %s", name, c)
		}
	}
}

func stubLogged(call string) bool {
	name, _, _ := strings.Cut(call, " ")
	switch name {
	case "docker", "systemctl", "systemd-run":
		return true
	}
	return false
}

func (w *phase2World) normalized(line string) string {
	line = strings.ReplaceAll(line, w.root, "<ROOT>")
	line = strings.ReplaceAll(line, livePort, "<LIVE_PORT>")
	for _, r := range []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`abox-probe-[a-z0-9-]+-[0-9]+-[0-9]+`), "abox-probe-<NAME>-<PID>-<RAND>"},
		{regexp.MustCompile(`hindsight-[0-9]{8}-[0-9]{6}\.dump`), "hindsight-<STAMP>.dump"},
		{regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z`), "<TIME>"},
		{regexp.MustCompile(`pid [0-9]+`), "pid <PID>"},
		{regexp.MustCompile(`\([0-9]+s ago\)`), "(<N>s ago)"},
		{regexp.MustCompile(`no heartbeat for [0-9]+s`), "no heartbeat for <N>s"},
		{regexp.MustCompile(`no completed cycle for [0-9]+s`), "no completed cycle for <N>s"},
		{regexp.MustCompile(`\(heartbeat [0-9]+s ago\)`), "(heartbeat <N>s ago)"},
		{regexp.MustCompile(`last cycle [0-9]+s ago`), "last cycle <N>s ago"},
	} {
		line = r.re.ReplaceAllString(line, r.with)
	}
	return line
}

func humanLines(c Checkup) []string {
	var out bytes.Buffer
	Checkup{Checks: c.Checks}.Human(&out)
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "  [") {
			lines = append(lines, line)
		}
	}
	return lines
}

func (w *phase2World) recordedStatus(world string) {
	now := w.ago(0)
	srv := `"server":{"url":"http://127.0.0.1:49380","version":"2.4.0","pid":123}`
	switch world {
	case "no-status":
		_ = os.Remove(w.p.Paused)
	case "idle", "hindsight-off":
		w.status(fmt.Sprintf(`{"state":"idle","heartbeat":"%s","updated_at":"%s",%s}`, now, now, srv))
	case "working":
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s}`, w.ago(60), now, now, srv))
	case "blocked":
		w.status(fmt.Sprintf(`{"state":"idle","last_outcome":{"run_id":"r1","source":"github","thread":"o/r#8","repo":"o/r","outcome":"blocked","reason":"tests failed","at":"%s"},"heartbeat":"%s","updated_at":"%s"}`, now, now, now))
	case "error":
		w.status(fmt.Sprintf(`{"state":"error","error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"%s","updated_at":"%s",%s}`, now, now, srv))
	case "rate-limited":
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","change":"o/r#34","started_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s,"rate_limited_until":"%s","rate_limit_attempts":2}`,
			w.ago(60), now, now, srv, w.ago(-60)))
	case "progress-ok", "progress-stalled", "heartbeat-stale":
		ages := map[string][2]int{"progress-ok": {2, 0}, "progress-stalled": {20, 0}, "heartbeat-stale": {1, 20}}[world]
		progress, beat := ages[0], ages[1]
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/r#8","repo":"o/r","started_at":"%s","last_progress_at":"%s"}],"heartbeat":"%s","updated_at":"%s",%s}`,
			w.ago(60), w.ago(progress), w.ago(beat), now, srv))
	case "working-with-error":
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"delivering","source":"github","thread":"o/r#8","repo":"o/r"}],"error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"%s","updated_at":"%s",%s}`, now, now, srv))
	case "c1-escapes-working":
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"building","source":"github","thread":"o/\u001b[2Jr#8","repo":"o/\u001b[2Jr"}],"error":"tests \u001b]0;pwned\u0007failed \u009b2J","heartbeat":"%s","updated_at":"%s",%s}`, now, now, srv))
	case "c1-escapes-blocked":
		w.status(fmt.Sprintf(`{"state":"idle","last_outcome":{"run_id":"r1","source":"github","thread":"o/\u001b[2Jr#8","repo":"o/\u001b[2Jr","outcome":"blocked","reason":"tests \u001b]0;pwned\u0007failed \u009b2J","at":"%s"},"heartbeat":"%s","updated_at":"%s",%s}`, now, now, now, srv))
	}
}

type recordedWorld struct {
	world string
	setup func(w *phase2World)
}

func recordedWorlds() []recordedWorld {
	okReply := `{"ok":true,"version":"2.4.0","pid":4242,"instance":"4242","model":"deepseek/deepseek-flash","models":{"triage":"deepseek/deepseek-flash","lead":"deepseek/deepseek-flash","builder":"deepseek/deepseek-flash","reviewer":"deepseek/deepseek-flash"}}` + "\n"
	cases := []recordedWorld{
		{"healthy", func(*phase2World) {}},
		{"gh-hosts", func(*phase2World) {}},
		{"missing-web-unit", func(w *phase2World) { _ = os.Remove(filepath.Join(w.p.Systemd, "abox-web.service")) }},
		{"web-disabled", func(w *phase2World) { w.writeManifest(w.onUse(boxInstalled), `,"web":{"enabled":false}`) }},
		{"static-unit", func(w *phase2World) { w.enabled["abox-web.service"] = "static" }},
		{"inactive-server", func(w *phase2World) { w.inactive[harnessSocket] = true }},
		{"hindsight-off", func(w *phase2World) {
			// Memory's record gone, Docker's and github's kept (as the replay)
			w.writeManifest(w.onUse(`,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","options_hash":"",` +
				`"status":"installed","digest":"sha256:0"},` + githubInstalled + `}`))
			w.recordedStatus("hindsight-off")
		}},
		// the live probe asks a harness that runs (the replay starts it)
		{"live", func(w *phase2World) { w.live(okReply, 0); w.inactive["abox-opencode.service"] = false }},
		{"live-role-missing", func(w *phase2World) {
			w.live(`{"ok":false,"error":"fake/unusable cannot be used (the fake refuses it)","problem":"unusable","model":"deepseek/deepseek-flash","provider":"deepseek"}`+"\n", 1)
			w.inactive["abox-opencode.service"] = false
		}},
	}
	for _, world := range []string{"no-status", "idle", "working", "blocked", "error", "rate-limited", "progress-ok",
		"progress-stalled", "heartbeat-stale", "working-with-error", "c1-escapes-working", "c1-escapes-blocked"} {
		cases = append(cases, recordedWorld{world, func(w *phase2World) { w.recordedStatus(world) }})
	}
	cases = append(cases,
		recordedWorld{"hindsight-down", func(w *phase2World) {
			w.recordedStatus("idle")
			w.inactive["abox-hindsight.service"] = true
		}},
	)
	return cases
}

// recordedCalls is testdata/golden/diag/group-calls.txt: each list of calls once, under `--- ` and the worlds that make it.
const recordedCalls = "../../testdata/golden/diag/group-calls.txt"

func goldenCalls(t *testing.T, world, got string) {
	t.Helper()
	data, err := clitest.ReadGolden(t, recordedCalls)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	for _, list := range strings.Split(string(data), "--- ")[1:] {
		worlds, want, _ := strings.Cut(list, "\n")
		if !slices.Contains(strings.Fields(worlds), world) {
			continue
		}
		if got != want {
			t.Errorf("calls:\n got:\n%s\nwant:\n%s", got, want)
		}
		return
	}
	t.Errorf("%s has no calls of %s (ABOX_GOLDEN_UPDATE=1 writes them)", recordedCalls, world)
}

func writeGoldenCalls(t *testing.T, worlds []string, calls map[string]string) {
	t.Helper()
	by := map[string][]string{}
	var lists []string
	for _, world := range worlds {
		if by[calls[world]] == nil {
			lists = append(lists, calls[world])
		}
		by[calls[world]] = append(by[calls[world]], world)
	}
	var out strings.Builder
	for _, list := range lists {
		fmt.Fprintf(&out, "--- %s\n%s", strings.Join(by[list], " "), list)
	}
	if err := os.WriteFile(recordedCalls, []byte(out.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheGroupsPrintTheRecordedLines(t *testing.T) {
	var worlds []string
	calls := map[string]string{}
	update := os.Getenv("ABOX_GOLDEN_UPDATE") == "1"
	for _, tc := range recordedWorlds() {
		t.Run(tc.world, func(t *testing.T) {
			w := newPhase2World(t)
			w.recordOnUse() // every recorded box: OpenCode starts on use and rests
			tc.setup(w)
			w.d.report = Checkup{}
			phase2Group.run(w.d)
			var got []string
			for _, line := range humanLines(w.d.report) {
				got = append(got, w.normalized(line))
			}
			want := recordedLines(t, tc.world, phase2Group)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("lines:\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			var ran strings.Builder
			for _, call := range w.run.Calls() {
				if stubLogged(call) {
					ran.WriteString(w.normalized(call) + "\n")
				}
			}
			worlds, calls[tc.world] = append(worlds, tc.world), ran.String()
			if !update {
				goldenCalls(t, tc.world, ran.String())
			}
		})
	}
	if update {
		writeGoldenCalls(t, worlds, calls)
	}
}

func TestThePhase2GroupFollowsTheFoundation(t *testing.T) {
	w := newPhase2World(t)
	var names []string
	for _, c := range w.d.Run().Checks {
		names = append(names, c.Name)
	}
	want := "distribution|architecture|instance manifest|manifest drift|service account|agents account|dev account|web account|manifest|" +
		"tool tree|abox binary|cli|" +
		"admin config|deployed config|telemetry|github credential|token reach|provider deepseek|model price|" +
		"server credential|credential sealing|code-host login|OpenCode|OpenCode|OpenCode config|skills store|repositories|people|" +
		"packaged units|extension docker|extension github|extension github|extension github|" +
		"extension hindsight|extension hindsight|extension hindsight|extension hindsight|extension hindsight|extension opencode|extension opencode|" +
		"unit files|units enabled|units active|" +
		"workspace helper|admin helper|backup|OpenCode server|web grants|web UI|trails|agentd|gateway|scratch cleanup|firewall|logs|standby"
	if got := strings.Join(names, "|"); got != want {
		t.Errorf("order:\n got %s\nwant %s", got, want)
	}
}

// The doctor's row per unit an extension's packages declare, by rule: no extension named.
func TestCheckPackagedUnits(t *testing.T) {
	const other = `,"extensions":{"rt":{"v":3,"origin":"outside","version":"1.0.0","status":"installed","manifest":` +
		`{"id":"rt","version":"1.0.0","name":"rt","description":"a runtime","packages":{"apt":["rt"],"units":["rt.service","rt-helper.service"]}}}}`
	up := ok("packaged units", "docker.service (docker's packages): active")
	for _, c := range []struct {
		name, extensions string
		inactive         string
		want             []Check
	}{
		{"Docker's, active", memoryInstalled, "", []Check{up}},
		{"Docker's, down", memoryInstalled, "docker.service",
			[]Check{fail("packaged units", "docker.service (docker's packages) is not active. Run sudo systemctl enable --now docker.service")}},
		{"another extension's, from its record", other, "rt-helper.service", []Check{ok("packaged units", "rt.service (rt's packages): active"),
			fail("packaged units", "rt-helper.service (rt's packages) is not active. Run sudo systemctl enable --now rt-helper.service")}},
		{"a failed install is not checked", `,"extensions":{"docker":{"v":3,"origin":"abox","version":"1.0.0","status":"failed"}}`, "",
			[]Check{ok("packaged units", "not installed (no extension needs one)")}},
		{"no extension", "", "", []Check{ok("packaged units", "not installed (no extension needs one)")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPhase2World(t)
			w.inactive[c.inactive] = true
			w.writeManifest(c.extensions)
			wantChecks(t, w.checkup((*Doctor).checkPackagedUnits).Checks, c.want...)
		})
	}
}

func TestCheckServerLiveBranches(t *testing.T) {
	model := func(m string) func(w *phase2World) {
		return func(w *phase2World) {
			w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"default": "deepseek/deepseek-flash"`, `"default": "`+m+`"`, 1), 0o644)
		}
	}
	const noModel = `{"ok":true,"version":"2.4.0","pid":4242,"instance":"4242","model":null}` + "\n"
	verified := ok("OpenCode server", "v2.4.0, instance 4242 (health answered)")
	for _, c := range []struct {
		name, probe string
		exit        int
		setup       func(w *phase2World)
		call        string
		want        []Check
	}{
		{"no provider key", noModel, 0, func(w *phase2World) { _ = os.Remove(filepath.Join(w.p.Credstore, "abox-provider-deepseek.cred")) },
			"doctor.ts --no-model-check", []Check{verified, warn("OpenCode model",
				"no key for the default model's provider, so the configured model is not verified. Add one with sudo abox provider login <provider>")}},
		{"no default model", noModel, 0, model(""), "",
			[]Check{verified, warn("OpenCode model", "no default model is configured. Set one with sudo abox model set default <provider/model>")}},
		{"no instance", `{"ok":true,"version":"2.4.0","pid":0}` + "\n", 0, nil, "",
			[]Check{fail("OpenCode server", `probe returned no usable version/instance: {"ok":true,"version":"2.4.0","pid":0}`)}},
		{"stderr", "", 1, func(w *phase2World) {
			w.serverProbe = func(sys.Cmd) sys.Result {
				return sys.Result{Stdout: []byte("starting\n"), Stderr: []byte("probe: missing tsx\n"), ExitCode: 1}
			}
		}, "", []Check{fail("OpenCode server", "harness probe failed: probe: missing tsx")}},
		{"no output", "", 1, nil, "", []Check{fail("OpenCode server", "harness probe failed: no output")}},
		{"the last error", `{"ok":false,"error":"the first"}` + "\nnoise\n" + `{"ok":false,"error":"the last","problem":"x"}` + "\n", 1, nil, "",
			[]Check{fail("OpenCode server", "harness probe failed: the last")}},
		{"a model", `{"ok":true,"version":"2.4.0","pid":4242,"instance":"4242","model":"deepseek/deepseek-flash"}` + "\n", 0, nil, "",
			[]Check{ok("OpenCode server", "v2.4.0, instance 4242, model deepseek/deepseek-flash")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPhase2World(t)
			w.live(c.probe, c.exit)
			if c.setup != nil {
				c.setup(w)
			}
			// every row of checkServer is the default harness's
			want := slices.Clone(c.want)
			for i := range want {
				want[i].Harness = "opencode"
			}
			wantChecks(t, w.checkup((*Doctor).checkServer).Checks, want...)
			if c.call != "" {
				wantCall(t, w.doctorWorld, c.call)
			}
		})
	}
}

// The doctor says "no model" once: after the model row (no model at all) the harness's model row says nothing.
func TestTheDoctorSaysNoModelOnce(t *testing.T) {
	w := newPhase2World(t)
	w.live(`{"ok":true,"version":"2.4.0","pid":4242,"instance":"4242","model":null}`+"\n", 0)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"default": "deepseek/deepseek-flash"`, `"default": ""`, 1), 0o644)
	w.d.warn("model", "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>")
	got := w.checkup((*Doctor).checkServer).Checks
	wantChecks(t, got, got[0], ok("OpenCode server", "v2.4.0, instance 4242 (health answered)").of("opencode"))
}

func TestTheServerProbeMergesItsStreams(t *testing.T) {
	w := newPhase2World(t)
	w.live("", 0)
	var cmd sys.Cmd
	w.serverProbe = func(c sys.Cmd) sys.Result {
		cmd = c
		return sys.Result{Stdout: []byte("{}\n"), ExitCode: 1}
	}
	_, _ = w.d.probeServer()
	if cmd.Stdout == nil || cmd.Stdout != cmd.Stderr {
		t.Errorf("the probe's stdout and stderr are not one writer: %v / %v", cmd.Stdout, cmd.Stderr)
	}
	if !slices.Contains(cmd.Env, "TSX_DISABLE_CACHE=1") {
		t.Errorf("the probe does not run through sys.RunNode: %v", cmd.Env)
	}
}

func TestCheckWebUnit(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Remove(filepath.Join(w.p.Tree, "web", "index.html"))
	w.write("etc/systemd/system/abox-web.service", "[Service]\nLoadCredentialEncrypted=x:/y\n", 0o644)
	unit := filepath.Join(w.p.Systemd, "abox-web.service")
	got := w.checkup((*Doctor).checkWeb).Checks
	wantChecks(t, got[:4],
		fail("web UI files", filepath.Join(w.p.Tree, "web", "index.html")+" is missing. Run sudo abox upgrade to install it"),
		fail("web port", unit+" does not set ABOX_WEB_PORT=49381. Run sudo abox doctor --fix"),
		fail("web credentials", unit+" loads a credential, but the web UI holds none by design"),
		fail("web sandbox", unit+" lost IPAddressDeny=any"))

	w = newPhase2World(t)
	socket := filepath.Join(w.p.Systemd, "abox-web.socket")
	_ = os.Remove(socket)
	if got := w.checkup((*Doctor).checkWeb).Checks[0]; got != fail("web port", "missing "+socket+": nothing holds the port while the server is down. Run sudo abox doctor --fix") {
		t.Errorf("no socket: %+v", got)
	}
	w = newPhase2World(t)
	socket = filepath.Join(w.p.Systemd, "abox-web.socket")
	w.write("etc/systemd/system/abox-web.socket", "[Socket]\nListenStream=0.0.0.0:49381\n", 0o644)
	if got := w.checkup((*Doctor).checkWeb).Checks[0]; got != fail("web port", socket+" does not listen on 127.0.0.1:49381. Run sudo abox doctor --fix") {
		t.Errorf("another address: %+v", got)
	}

	w = newPhase2World(t)
	grants := filepath.Join(w.p.Etc, "web", "grants")
	if err := os.Chmod(grants, 0o770); err != nil {
		t.Fatal(err)
	}
	if got := w.checkup((*Doctor).checkWeb).Checks[0]; got != fail("web grants", grants+" is mode 770. It must not be writable by the service or readable by others (0750)") {
		t.Errorf("grants: %+v", got)
	}

	w = newPhase2World(t)
	grants = filepath.Join(w.p.Etc, "web", "grants")
	if !setMode(t, grants, 0o2750) {
		return
	}
	if got := w.checkup((*Doctor).checkWeb).Checks[0]; got != ok("web grants", grants+" is closed to others") {
		t.Errorf("a setgid 2750 grants directory: %+v", got)
	}
}

func TestCheckWebLive(t *testing.T) {
	const header = "State Recv-Q Send-Q Local Address:Port Peer Address:Port\n"
	live := func(ss, healthz string) *phase2World {
		w := newPhase2World(t)
		w.env["ABOX_TEST_WEB_LIVE"] = "1"
		w.listen(ss)
		w.healthz = healthz
		return w
	}
	webLine := func(w *phase2World) Check {
		for _, c := range w.checkup((*Doctor).checkWeb).Checks {
			if c.Name == "web UI" || c.Name == "web bind" {
				return c
			}
		}
		return Check{}
	}

	w := live("LISTEN 0 511 127.0.0.1:49381 0.0.0.0:*\n", `{"ok":true,"version":"1.2.3"}`)
	if got := webLine(w); got != ok("web UI", "listening on 127.0.0.1:49381 only, healthz ok. Run sudo abox web for a login link") {
		t.Errorf("healthy: %+v", got)
	}
	noCall(t, w.doctorWorld, "ss")
	wantCall(t, w.doctorWorld, "abox-test-http GET http://127.0.0.1:49381/healthz --max-time 2")

	// a port is compared as a number (49381 must not match 493810)
	w = live(header+"LISTEN 0 511 0.0.0.0:49381 0.0.0.0:*\nLISTEN 0 511 127.0.0.1:49381 0.0.0.0:*\nLISTEN 0 511 [::]:49381 [::]:*\n", "")
	if got := webLine(w); got != fail("web bind", "port 49381 is open on 0.0.0.0:49381 [::]:49381. The web UI must listen on 127.0.0.1 only. Stop that listener and run sudo abox doctor --fix") {
		t.Errorf("bind: %+v", got)
	}

	w = live(header, "")
	if got := webLine(w); got != fail("web UI", "nothing is listening on 127.0.0.1:49381. Check systemctl status abox-web.service and sudo abox journal -n 50") {
		t.Errorf("nothing listening: %+v", got)
	}

	w = live("LISTEN 0 511 127.0.0.1:49381 0.0.0.0:*\n", `{"ok":true,"version":"1.2.3"}`)
	w.socketState = "inactive"
	if got := webLine(w); got != fail("web UI", "127.0.0.1:49381 is open, but not by systemd's abox-web.socket (abox-web.socket is inactive). Another process may hold it. Check systemctl status abox-web.socket, then run sudo abox doctor --fix") {
		t.Errorf("not the socket's: %+v", got)
	}
	noCall(t, w.doctorWorld, "/healthz")

	w = live("LISTEN 0 511 127.0.0.1:49381 0.0.0.0:*\n", `{"ok":false}`)
	if got := webLine(w); got != fail("web UI", "127.0.0.1:49381 is open but /healthz does not answer") {
		t.Errorf("healthz: %+v", got)
	}

	// a port changed by hand: a drop-in on each unit, read as systemd reads them
	customPort := func(w *phase2World, socket string) {
		w.write("etc/systemd/system/abox-web.service.d/port.conf", "[Service]\nEnvironment=ABOX_WEB_PORT=50123\n", 0o644)
		if socket != "" {
			w.write("etc/systemd/system/abox-web.socket.d/port.conf", socket, 0o644)
		}
	}
	w = live("LISTEN 0 511 127.0.0.1:50123 0.0.0.0:*\n", `{"ok":true,"version":"1.3.0"}`)
	customPort(w, "[Socket]\nListenStream=\nListenStream=127.0.0.1:50123\n")
	for _, c := range w.checkup((*Doctor).checkWeb).Checks {
		if c.Name == "web port" {
			t.Errorf("a custom port on both units: %+v", c)
		}
	}
	if got := webLine(w); got != ok("web UI", "listening on 127.0.0.1:50123 only, healthz ok. Run sudo abox web for a login link") {
		t.Errorf("a custom port: %+v", got)
	}
	wantCall(t, w.doctorWorld, "abox-test-http GET http://127.0.0.1:50123/healthz --max-time 2")
	portLine := func(w *phase2World) Check {
		for _, c := range w.checkup((*Doctor).checkWeb).Checks {
			if c.Name == "web port" {
				return c
			}
		}
		return Check{}
	}
	// a socket's drop-in without the reset adds a listener
	for socketDropIn, listens := range map[string]string{
		"": "127.0.0.1:49381",
		"[Socket]\nListenStream=127.0.0.1:50123\n": "127.0.0.1:49381 and 127.0.0.1:50123",
	} {
		w = live("LISTEN 0 511 127.0.0.1:49381 0.0.0.0:*\n", "")
		customPort(w, socketDropIn)
		unit, socket := filepath.Join(w.p.Systemd, "abox-web.service"), filepath.Join(w.p.Systemd, "abox-web.socket")
		if got := portLine(w); got != fail("web port", unit+" serves on port 50123, but "+socket+" listens on "+listens+
			". Give both the same port with a drop-in on each. The socket's drop-in starts with an empty ListenStream=") {
			t.Errorf("listens on %s: %+v", listens, got)
		}
	}
}

func TestCheckTrailsAndErrors(t *testing.T) {
	w := newPhase2World(t)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"max_cost_per_day_usd": 15}`, `"max_cost_per_day_usd": 15, "trail_max_mb": 1}`, 1), 0o644)
	w.write("home/abox/.local/state/abox/trails/run.jsonl", strings.Repeat("x", 3<<20), 0o600)
	w.status(`{"state":"idle","trail_errors":3}`)
	var got []Check
	for _, c := range w.checkup((*Doctor).checkWeb).Checks {
		if c.Name == "trails" || c.Name == "trail errors" {
			got = append(got, c)
		}
	}
	wantChecks(t, got,
		warn("trails", "3 MB of trails exceeds limits.trail_max_mb (1). The next daily prune shrinks them"),
		warn("trail errors", "agentd counted 3 trail write errors since it started, so the web UI may miss steps. See sudo abox journal"))

	// one error is one error, as the web's banner says it (R-PARITY-4)
	w = newPhase2World(t)
	w.status(`{"state":"idle","trail_errors":1}`)
	wantChecks(t, only(w.checkup((*Doctor).checkWeb).Checks, "trail errors"),
		warn("trail errors", "agentd counted 1 trail write error since it started, so the web UI may miss steps. See sudo abox journal"))

	w = newPhase2World(t)
	w.write("var/lib/abox-web/index.db", strings.Repeat("x", 2<<20), 0o600)
	for _, c := range w.checkup((*Doctor).checkWeb).Checks {
		if c.Name == "trails" && c != ok("trails", "0 MB of trails (cap 1024 MB), index 2 MB (derived, rebuildable)") {
			t.Errorf("index: %+v", c)
		}
	}
	// no trails directory, or one that is a link out of the home: nothing is measured
	for _, link := range []bool{false, true} {
		w = newPhase2World(t)
		trails := filepath.Join(w.p.Home, ".local", "state", "abox", "trails")
		_ = os.RemoveAll(trails)
		if link {
			w.write("outside/big", strings.Repeat("x", 3<<20), 0o600)
			if err := os.Symlink(filepath.Join(w.root, "outside"), trails); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range w.checkup((*Doctor).checkWeb).Checks {
			if c.Name == "trails" {
				t.Errorf("link %v: %+v", link, c)
			}
		}
	}
}

func TestCheckAgentdStates(t *testing.T) {
	cases := []struct {
		name, doc string
		want      []Check
	}{
		{"idle and stale", `{"state":"idle","heartbeat":"AGO45"}`, []Check{warn("agentd", "no completed cycle for 2700s. Check that abox-agentd.service is running")}},
		{"paused without the switch", `{"state":"paused","heartbeat":"AGO0"}`, []Check{warn("agentd", "the status shows standby, but STANDBY is missing. The daemon takes new work at its next tick")}},
		{"another state", `{"state":"booting","heartbeat":"AGO0"}`, []Check{ok("agentd", "booting")}},
		{"no state", `{"heartbeat":"AGO0"}`, []Check{ok("agentd", "unknown")}},
		{"not json", `not json`, []Check{ok("agentd", "unknown")}},
		{"updated_at stands in", `{"state":"idle","updated_at":"AGO40"}`, []Check{warn("agentd", "no completed cycle for 2400s. Check that abox-agentd.service is running")}},
		{"an error without its text", `{"state":"error","heartbeat":"AGO0"}`, []Check{fail("agentd", "last cycle failed: unknown")}},
		{"the backoff is over", `{"state":"idle","heartbeat":"AGO0","rate_limited_until":"AGO1"}`, []Check{ok("agentd", "idle (last cycle 0s ago)")}},
		{"one run", `{"state":"running","runs":[{"source":"github","thread":"o/r#8","repo":"o/r","phase":"triaging","last_progress_at":"AGO3"}],"heartbeat":"AGO0"}`,
			[]Check{ok("agentd", "triaging (heartbeat 0s ago)"), ok("progress", "triaging: last output or cost 3 min ago")}},
		{"two runs, one stalled", `{"state":"running","runs":[{"source":"github","thread":"o/r#8","repo":"o/r","phase":"triaging","last_progress_at":"AGO3"},` +
			`{"source":"github","thread":"o/s#2","repo":"o/s","phase":"building","last_progress_at":"AGO1","last_activity_at":"AGO20"},{"source":"github","thread":"o/t#4","repo":"o/t","phase":"delivering"}],"heartbeat":"AGO0"}`,
			[]Check{ok("agentd", "triaging, building, delivering (heartbeat 0s ago)"), ok("progress", "o/r#8 triaging: last output or cost 3 min ago"),
				fail("progress", "o/s#2 building: no agent activity for 20 min (limits.stall_min 10). agentd interrupts a silent turn and nudges it once before it blocks the run; a long-running tool call may still be working. See sudo abox journal -n 50, or comment `/abox stop` on the issue")}},
		{"the last run blocked", `{"state":"idle","heartbeat":"AGO0","last_outcome":{"source":"github","thread":"o/r#8","repo":"o/r","outcome":"blocked","reason":"tests failed"}}`,
			[]Check{warn("agentd", "last run blocked: tests failed")}},
		{"the last run delivered", `{"state":"idle","heartbeat":"AGO0","last_outcome":{"source":"github","thread":"o/r#8","repo":"o/r","outcome":"delivered"}}`,
			[]Check{ok("agentd", "idle (last cycle 0s ago)")}},
		// a source's credential refused: its hint, a warning; the repo host's own source's is the top-level error, said once
		{"a source's credential refused", `{"state":"idle","heartbeat":"AGO0","sources":{"github":{"state":"ok"},"inbox":{"state":"error","error":"the inbox rejected its key: sudo abox ext config inbox"}}}`,
			[]Check{ok("agentd", "idle (last cycle 0s ago)"), warn("agentd", "source inbox: the inbox rejected its key: sudo abox ext config inbox")}},
		{"the repo host's own source's, said once", `{"state":"error","error":"GitHub rejected the token: sudo abox auth set github_token","heartbeat":"AGO0","sources":{"github":{"state":"error","error":"GitHub rejected the token: sudo abox auth set github_token"}}}`,
			[]Check{fail("agentd", "last cycle failed: GitHub rejected the token: sudo abox auth set github_token")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPhase2World(t)
			doc := regexp.MustCompile(`AGO([0-9]+)`).ReplaceAllStringFunc(tc.doc, func(m string) string {
				var n int
				_, _ = fmt.Sscanf(m, "AGO%d", &n)
				return w.ago(n)
			})
			w.status(doc)
			want := make([]Check, len(tc.want))
			for i, c := range tc.want {
				c.Detail = strings.ReplaceAll(c.Detail, "STANDBY is", w.p.Paused+" is")
				want[i] = c
			}
			wantChecks(t, w.checkup((*Doctor).checkAgentd).Checks, want...)
		})
	}
}

// The window is the deployed config's limits.stall_min (10 when absent, fractions kept, 0 says the check is off); the
// stamp is the run's last activity, else its last output or cost.
func TestCheckProgressWindow(t *testing.T) {
	stalled := func(limits, run string, phase string) []Check {
		w := newPhase2World(t)
		w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"max_fix_loops": 2`, limits+`"max_fix_loops": 2`, 1), 0o644)
		run = regexp.MustCompile(`AGO([0-9]+)`).ReplaceAllStringFunc(run, func(m string) string {
			var n int
			_, _ = fmt.Sscanf(m, "AGO%d", &n)
			return w.ago(n)
		})
		w.status(fmt.Sprintf(`{"state":"running","runs":[{"phase":"%s",%s}],"heartbeat":"%s"}`, phase, run, w.ago(0)))
		return w.checkup((*Doctor).checkAgentd).Checks
	}
	if got := stalled(`"stall_min": 5, `, `"last_activity_at":"AGO6","last_progress_at":"AGO1"`, "correcting"); len(got) != 2 || got[1] != fail("progress", "correcting: no agent activity for 6 min (limits.stall_min 5). agentd interrupts a silent turn and nudges it once before it blocks the run; a long-running tool call may still be working. See sudo abox journal -n 50, or comment `/abox stop` on the issue") {
		t.Errorf("window 5: %s", showChecks(got))
	}
	if got := stalled(``, `"last_activity_at":"AGO9","last_progress_at":"AGO30"`, "building"); len(got) != 2 || got[1] != ok("progress", "building: last agent activity 9 min ago") {
		t.Errorf("absent, the window is 10, and the activity wins: %s", showChecks(got))
	}
	if got := stalled(`"stall_min": 0.5, `, `"last_progress_at":"AGO1"`, "building"); len(got) != 2 || got[1].Status != StatusFail || !strings.Contains(got[1].Detail, "no output or cost for 1 min (limits.stall_min 0.5)") {
		t.Errorf("a fraction, and no activity yet: %s", showChecks(got))
	}
	if got := stalled(`"stall_min": 0, `, `"last_activity_at":"AGO600"`, "triaging"); len(got) != 2 || got[1] != ok("progress", "triaging: last agent activity 600 min ago (limits.stall_min is 0: no stalled-run check)") {
		t.Errorf("0 is off: %s", showChecks(got))
	}
	if got := stalled(``, `"last_activity_at":"AGO60"`, "delivering"); len(got) != 1 {
		t.Errorf("delivery is not judged: %s", showChecks(got))
	}
}

func TestCheckBudgets(t *testing.T) {
	today := "2026-11-13"
	cases := []struct {
		name, doc string
		want      []Check
	}{
		{"no figure", `{"state":"idle"}`, nil},
		{"under", `{"spend_today_usd":0.42,"spend_day":"TODAY","budget_day_usd":15}`, []Check{ok("budget", "$0.42 of $15.00 spent today (UTC) by runs, $0.00 by sessions")}},
		{"80 percent", `{"spend_today_usd":12,"spend_day":"TODAY","budget_day_usd":15}`, []Check{warn("budget", "$12.00 of $15.00 spent today (UTC) by runs, $0.00 by sessions. The runs spent 80 % or more of their daily limit. At the limit, no new run starts until 00:00 UTC (limits.max_cost_per_day_usd)")}},
		{"reached", `{"spend_today_usd":15.5,"spend_day":"TODAY","budget_day_usd":15}`, []Check{warn("budget", "$15.50 of $15.00 spent today (UTC) by runs, $0.00 by sessions. The runs' daily limit is reached, so no new run starts until 00:00 UTC (limits.max_cost_per_day_usd)")}},
		{"no limit", `{"spend_today_usd":0.0071,"budget_day_usd":0}`, []Check{ok("budget", "$0.0071 spent today (UTC) by runs, $0.00 by sessions, with no daily limit")}},
		{"yesterday's figure", `{"spend_today_usd":99,"spend_day":"2026-11-12","budget_day_usd":15}`, []Check{ok("budget", "$0.00 of $15.00 spent today (UTC) by runs, $0.00 by sessions")}},
		{"unpriced", `{"spend_today_usd":0,"budget_day_usd":15,"unpriced_models":["acme/fast","acme/slow"]}`, []Check{
			ok("budget", "$0.00 of $15.00 spent today (UTC) by runs, $0.00 by sessions"),
			warn("unpriced model", "no price for acme/fast: its cost shows as $0 and no cost limit applies to it. Set models.<id>.cost in the config"),
			warn("unpriced model", "no price for acme/slow: its cost shows as $0 and no cost limit applies to it. Set models.<id>.cost in the config")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPhase2World(t)
			w.status(strings.ReplaceAll(tc.doc, "TODAY", today))
			wantChecks(t, w.checkup((*Doctor).checkBudgets).Checks, tc.want...)
		})
	}
	w := newPhase2World(t)
	wantChecks(t, w.checkup((*Doctor).checkBudgets).Checks) // no status file: nothing
}

// a link at the status file is not followed (its state reads as unknown), and a fifo is not a status file
func TestTheStatusFileIsReadThroughTheHome(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Remove(w.p.Paused)
	w.write("outside/status.json", `{"state":"error","error":"from outside"}`, 0o644)
	statusPath := filepath.Join(w.p.Home, ".local", "state", "abox", "status.json")
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.root, "outside", "status.json"), statusPath); err != nil {
		t.Fatal(err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAgentd).Checks, ok("agentd", "unknown"))

	w = newPhase2World(t)
	_ = os.Remove(w.p.Paused)
	statusPath = filepath.Join(w.p.Home, ".local", "state", "abox", "status.json")
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(statusPath, 0o600); err != nil {
		t.Skip("no fifo here:", err)
	}
	wantChecks(t, w.checkup((*Doctor).checkAgentd).Checks, warn("agentd", "no status yet at "+statusPath))
}

func TestCheckSecretsProxy(t *testing.T) {
	w := newPhase2World(t)
	wantChecks(t, w.checkup((*Doctor).checkSecretsProxy).Checks)

	secretBox := func() *phase2World {
		w := newPhase2World(t)
		cred := box.RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")
		w.writeManifest(`,"repo_secrets":[{"repo":"acme/web","name":"STRIPE_SECRET_KEY","class":"secret","credential":"` + cred +
			`","hosts":["api.stripe.com"],"placeholder":"sk_test_ABOXPH` + strings.Repeat("a", 32) + `","created_at":"x","updated_at":"x"}]`)
		w.write("etc/systemd/system/"+box.SecretsProxyUnit, "[Service]\n", 0o644)
		w.write("etc/systemd/system/"+box.SecretsProxySocketUnit, "[Socket]\n", 0o644)
		for _, c := range []string{cred, box.SecretsCAKey} {
			w.write("etc/credstore.encrypted/"+box.CredentialFile(c), "sealed\n", 0o600)
		}
		cert, key, err := box.NewProxyCA([]string{"api.stripe.com"}, w.sess.Now(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		key.Destroy()
		w.write("etc/abox/proxy/ca.crt", string(cert), 0o644)
		w.write("etc/ssl/certs/ca-certificates.crt", "SYSTEM CERTS\n", 0o644)
		w.write("etc/abox/proxy/ca-bundle.pem", "SYSTEM CERTS\n"+string(cert), 0o644)
		return w
	}
	w = secretBox()
	wantChecks(t, w.checkup((*Doctor).checkSecretsProxy).Checks, ok("secrets proxy", "1 secret(s) for 1 host(s), and the box CA is current"))
	w = secretBox()
	w.write("etc/ssl/certs/ca-certificates.crt", "SYSTEM CERTS\nA NEW ONE\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkSecretsProxy).Checks, warn("secrets proxy", "its CA bundle is not the system's certificates "+
		"and the box CA as they are now (ca-certificates changed since). Run sudo abox config sync to rebuild it"))
	// a CA ending within 30 days, made on the world's clock as the doctor reads it (on the real one it ages out)
	w = secretBox()
	cert, key, err := box.NewProxyCA([]string{"api.stripe.com"}, w.sess.Now().Add(-340*24*time.Hour), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key.Destroy()
	w.write("etc/abox/proxy/ca.crt", string(cert), 0o644)
	if got := w.checkup((*Doctor).checkSecretsProxy).Checks; len(got) != 1 || got[0].Status != StatusWarn || !strings.Contains(got[0].Detail, "ends within 30 days") {
		t.Errorf("a CA near its end: %+v", got)
	}
	w = secretBox()
	w.inactive[box.SecretsProxyUnit] = true
	if got := w.checkup((*Doctor).checkSecretsProxy).Checks; len(got) != 1 || got[0].Status != StatusFail {
		t.Errorf("an inactive proxy: %+v", got)
	}
	w = secretBox()
	w.inactive[box.SecretsProxySocketUnit] = true
	wantChecks(t, w.checkup((*Doctor).checkSecretsProxy).Checks,
		fail("secrets proxy", "abox-secrets-proxy.socket is not enabled and active. Run sudo abox config sync to make it again"))
	w = secretBox()
	w.write("proc/net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		"   0: 0100007F:C0E6 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1002        0 12345 1 0000000000000000 100 0 0 10 0\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkSecretsProxy).Checks,
		fail("secrets proxy", "127.0.0.1:49382 is held by uid 1002, not by root's abox-secrets-proxy.socket. Stop that process, then run sudo systemctl restart abox-secrets-proxy.socket"))
	w = secretBox()
	_ = os.Remove(filepath.Join(w.root, "etc/abox/proxy/ca.crt"))
	if got := w.checkup((*Doctor).checkSecretsProxy).Checks; len(got) != 1 || got[0].Status != StatusWarn {
		t.Errorf("a missing CA: %+v", got)
	}
	w = secretBox()
	_ = os.Remove(filepath.Join(w.root, "etc/credstore.encrypted", box.CredentialFile(box.SecretsCAKey)))
	if got := w.checkup((*Doctor).checkSecretsProxy).Checks; len(got) != 1 || !strings.Contains(got[0].Detail, "the box CA's key") {
		t.Errorf("an unsealed CA key: %+v", got)
	}
}

// Nothing sealed is read: a public-suffix binding, a secret bound to the repo host's domain and a plain value shaped
// like a credential warn.
func TestCheckSecretValues(t *testing.T) {
	w := newPhase2World(t)
	w.host.Remote = "https://github.com" // the github extension's remote: its domain is the repo host's
	w.bindHost(true)
	wantChecks(t, w.checkup((*Doctor).checkSecretValues).Checks)
	rec := func(name, class, hosts string) string {
		cred := ""
		if class == "secret" {
			cred = box.RepoSecretCredential("acme/web", name)
		}
		return `{"repo":"acme/web","name":"` + name + `","class":"` + class + `","credential":"` + cred + `","hosts":[` + hosts +
			`],"placeholder":"","created_at":"x","updated_at":"x"}`
	}
	w.writeManifest(`,"repo_secrets":[` + rec("STRIPE_SECRET_KEY", "secret", `"api.stripe.com"`) + `,` + rec("APP_MODE", "plain", "") + `]`)
	w.write("etc/abox/repo-env/acme__web.env", "STRIPE_SECRET_KEY=sk_test_ABOXPHx\nAPP_MODE=staging\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkSecretValues).Checks)
	w.writeManifest(`,"repo_secrets":[` + rec("PREVIEW_TOKEN", "secret", `"*.vercel.app"`) + `,` + rec("NODE_AUTH_TOKEN", "secret", `"npm.pkg.github.com"`) +
		`,` + rec("DEPLOY_KEY", "plain", "") + `,` + rec("BUCKET_TOKEN", "secret", `"*.r2.dev","*.example.com"`) + `]`)
	w.write("etc/abox/repo-env/acme__web.env", "DEPLOY_KEY="+testkey.Of("classic", "0123456789abcdefghijABCDE")+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkSecretValues).Checks,
		warn("secret bindings", "bound to every site under a public suffix: acme/web PREVIEW_TOKEN (*.vercel.app), acme/web BUCKET_TOKEN (*.r2.dev). "+
			"Run sudo abox secret set ... --host with the exact host names to set them again"),
		warn("credential values", "the agents could act with acme/web DEPLOY_KEY (a plain value shaped like a credential), "+
			"acme/web NODE_AUTH_TOKEN (bound to npm.pkg.github.com, the repo host's), which abox otherwise never lets them. A package registry needs only a token that can read packages"))

	// a binding from before the proxy refused the local network
	w = newPhase2World(t)
	w.bindHost(true)
	w.writeManifest(`,"repo_secrets":[` + rec("NAS_TOKEN", "secret", `"nas.local","api.stripe.com"`) + `,` + rec("CORP_TOKEN", "secret", `"*.corp.internal"`) + `]`)
	wantChecks(t, w.checkup((*Doctor).checkSecretValues).Checks,
		warn("secret bindings", "bound to a host of the local network, which the secrets proxy does not reach: acme/web NAS_TOKEN (nas.local), "+
			"acme/web CORP_TOKEN (*.corp.internal). Run sudo abox secret set ... --host with a host of the internet, or sudo abox secret rm"))

	// another repo host: its domain is the one, and a GitLab-shaped plain value warns
	w = newPhase2World(t)
	w.hostID = "forge"
	w.host.Remote = "https://gitlab.example.com"
	w.bindHost(true)
	w.writeManifest(`,"repo_secrets":[` + rec("NODE_AUTH_TOKEN", "secret", `"npm.pkg.github.com"`) + `,` + rec("REGISTRY_TOKEN", "secret", `"registry.gitlab.example.com"`) +
		`,` + rec("CI_TOKEN", "secret", `"*.gitlab.example.com"`) + `,` + rec("DEPLOY_KEY", "plain", "") + `]`)
	w.write("etc/abox/repo-env/acme__web.env", "DEPLOY_KEY="+testkey.Of("gitlab", "AbCdEfGhIjKlMnOpQrSt")+"\n", 0o644)
	wantChecks(t, w.checkup((*Doctor).checkSecretValues).Checks,
		warn("credential values", "the agents could act with acme/web CI_TOKEN (bound to *.gitlab.example.com, the repo host's), "+
			"acme/web DEPLOY_KEY (a plain value shaped like a credential), acme/web REGISTRY_TOKEN (bound to registry.gitlab.example.com, the repo host's), "+
			"which abox otherwise never lets them. A package registry needs only a token that can read packages"))
	if asked := w.asked("/repo/remote"); len(asked) != 1 {
		t.Errorf("remote asked once a run: %q", asked)
	}
}

func TestCheckCapacity(t *testing.T) {
	capacity := func(cores int, memGiB uint64, override int) string {
		c := box.ComputeCapacity(box.Machine{Cores: cores, MemTotalBytes: memGiB << 30, DiskFreeBytes: 115 << 30}, override, time.Unix(0, 0))
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	measured := func(w *phase2World, cores string, memKB, availKB, diskKB string) {
		w.write("proc/meminfo", "MemTotal: "+memKB+" kB\nMemAvailable: "+availKB+" kB\n", 0o644)
		w.run.On("nproc").Prints(cores + "\n")
		w.run.On("df", "-Pk").Prints("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 500000000 1000 " + diskKB + " 1% /\n")
	}
	const gibKB = "33554432" // 32 GiB
	cases := []struct {
		name  string
		setup func(w *phase2World)
		want  []Check
	}{
		{"a sandbox that cannot be measured", func(w *phase2World) {}, nil},
		{"missing on a measured box", func(w *phase2World) { measured(w, "16", gibKB, "20000000", "120586240") },
			[]Check{warn("capacity", "CAPACITY is missing, so agentd runs one job at a time. Run sudo abox config sync")}},
		{"not valid", func(w *phase2World) { w.write("etc/abox/capacity.json", `{"slots":0}`, 0o644) },
			[]Check{warn("capacity", "capacity.json: slots 0 is outside 1-16, so agentd runs one job at a time. Run sudo abox config sync")}},
		{"healthy", func(w *phase2World) {
			measured(w, "16", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
		}, []Check{ok("capacity", "7 runs at once (limited by cpu)")}},
		{"one run", func(w *phase2World) {
			measured(w, "4", "8388608", "6000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(4, 8, 0), 0o644)
		}, []Check{ok("capacity", "1 run at once (limited by cpu)")}},
		{"set, within half", func(w *phase2World) {
			measured(w, "16", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 3), 0o644)
		}, []Check{ok("capacity", "3 runs at once (set by limits.max_parallel_runs, while the box's cpu allows 7)")}},
		{"set more than half over", func(w *phase2World) {
			measured(w, "16", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 11), 0o644)
		}, []Check{warn("capacity", "limits.max_parallel_runs is 11, more than half over the 7 the box carries (limited by cpu), so runs may run short of processor time")}},
		{"builders within the cores", func(w *phase2World) {
			measured(w, "16", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
			w.write("etc/abox/config.json", `{"limits": {"max_builders_per_run": 2}}`, 0o644)
		}, []Check{ok("capacity", "7 runs at once (limited by cpu)")}},
		{"builders over the cores", func(w *phase2World) {
			measured(w, "16", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
			w.write("etc/abox/config.json", `{"limits": {"max_builders_per_run": 6}}`, 0o644)
		}, []Check{warn("capacity", "limits.max_builders_per_run is 6, so 7 runs at once may run 42 builders on 16 cores and run short of processor time")}},
		{"other hardware", func(w *phase2World) {
			measured(w, "8", gibKB, "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
		}, []Check{warn("capacity", "CAPACITY describes other hardware (16 cores, 32.0 GiB) than the box has (8 cores, 32.0 GiB). Run sudo abox config sync")}},
		// after a boot MemTotal moves by a few KiB to MiB: the same hardware, silent
		{"the same hardware after a boot", func(w *phase2World) {
			measured(w, "16", "33550336", "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
		}, []Check{ok("capacity", "7 runs at once (limited by cpu)")}},
		{"more memory", func(w *phase2World) {
			measured(w, "16", "35651584", "20000000", "120586240")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
		}, []Check{warn("capacity", "CAPACITY describes other hardware (16 cores, 32.0 GiB) than the box has (16 cores, 34.0 GiB). Run sudo abox config sync")}},
		{"short of memory and disk", func(w *phase2World) {
			measured(w, "16", gibKB, "1048576", "5242880")
			w.write("etc/abox/capacity.json", capacity(16, 32, 0), 0o644)
		}, []Check{warn("capacity", "1.0 GiB of memory available, less than one run needs (3 GiB), so a new run waits for more"),
			warn("capacity", "5.0 GiB free on the agents' disk, less than one run needs (10 GiB), so a new run waits for more")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPhase2World(t)
			tc.setup(w)
			want := make([]Check, len(tc.want))
			for i, c := range tc.want {
				c.Detail = strings.ReplaceAll(c.Detail, "CAPACITY", box.CapacityFile(w.p))
				want[i] = c
			}
			wantChecks(t, w.checkup((*Doctor).checkCapacity).Checks, want...)
		})
	}
}

func TestCheckBackup(t *testing.T) {
	archive := func(w *phase2World, name string, age time.Duration) string {
		path := filepath.Join(box.BackupsDir(w.p), name)
		w.write(w.rel(path), "x", 0o600)
		w.touch(path, age)
		return path
	}
	dir := func(w *phase2World) string { return box.BackupsDir(w.p) }
	for _, c := range []struct {
		name  string
		plant func(w *phase2World)
		want  func(w *phase2World) Check
	}{
		{"none", func(*phase2World) {},
			func(w *phase2World) Check {
				return warn("backup", "no archive in "+dir(w)+" yet. Run sudo abox backup to take one")
			}},
		{"fresh, the newest by its stamp", func(w *phase2World) {
			archive(w, "abox-20261113T020000Z.tar.gz", time.Hour)
			archive(w, "abox-20261112T020000Z.tar.gz", 0)
			archive(w, "hindsight-20261113T030000Z.tar.gz", 0)
		}, func(*phase2World) Check { return ok("backup", "abox-20261113T020000Z.tar.gz, 1h old") }},
		{"stale", func(w *phase2World) { archive(w, "abox-20261111T020000Z.tar.gz", 49*time.Hour) },
			func(w *phase2World) Check {
				return warn("backup", "the newest is 49h old: "+dir(w)+"/abox-20261111T020000Z.tar.gz. See journalctl -u abox-backup.service")
			}},
		{"off", func(w *phase2World) {
			w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"limits"`, `"backup": {"scheduled": false}, "limits"`, 1), 0o644)
		}, func(*phase2World) Check {
			return ok("backup", "the nightly backup is off (backup.scheduled). Run sudo abox backup to take one")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPhase2World(t)
			c.plant(w)
			wantChecks(t, w.only((*Doctor).checkBackup), c.want(w))
		})
	}
}

// The owed restarts are a row only while one is owed, naming the runs they wait for.
func TestCheckRestartOwed(t *testing.T) {
	runs := `{"state":"running","runs":[{"source":"github","thread":"o/r#8","repo":"o/r","phase":"building"},{"source":"github","thread":"o/s#2","repo":"o/s","phase":"waiting"}]}`
	const line = "restart owed: abox-opencode.service, docker (agents) (1 run running): new runs wait, and each restarts once none is in flight"
	for _, c := range []struct {
		name     string
		owed     bool
		inactive bool
		want     []Check
	}{
		{"nothing owed", false, false, nil},
		{"owed", true, false, []Check{warn("restart owed", line)}},
		{"owed, its path unit stopped", true, true, []Check{warn("restart owed", line+". abox-restart-owed.path is not active. Run sudo abox doctor --fix to start it")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPhase2World(t)
			w.status(runs)
			if c.owed {
				w.write("etc/abox/restart-owed", `{"units":[{"unit":"abox-opencode.service","reason":"provider deepseek's new key","at":"2026-11-13T11:00:00Z"},`+
					`{"unit":"docker.service","as":"agents","reason":"r","at":"2026-11-13T11:00:00Z"}]}`+"\n", 0o644)
			}
			w.inactive[box.RestartOwedPathUnit] = c.inactive
			wantChecks(t, w.checkup((*Doctor).checkRestartOwed).Checks, c.want...)
		})
	}
}

// The extensions' slice is a unit file the doctor wants; a static slice is neither enabled nor active on its own, so
// systemd is not asked of it.
func TestCheckUnitsWantsTheExtensionsSlice(t *testing.T) {
	w := newPhase2World(t)
	_ = os.Remove(filepath.Join(w.p.Systemd, box.ExtSliceUnit))
	wantChecks(t, w.checkup((*Doctor).checkUnits).Checks, fail("unit files", "missing: "+box.ExtSliceUnit),
		ok("units enabled", "survive reboot"), ok("units active", "running"))
	for _, call := range w.run.Calls() {
		if strings.Contains(call, box.ExtSliceUnit) {
			t.Errorf("systemd was asked of the slice: %q", call)
		}
	}
}
