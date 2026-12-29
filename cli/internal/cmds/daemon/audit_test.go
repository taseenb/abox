package daemon_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cmds/daemon"
	"github.com/taseenb/abox/cli/internal/ops"
)

func TestAuditShowsTheTrail(t *testing.T) {
	root := box(t, "")
	if code, out, errOut := run(t, root, nil, "audit"); code != 0 || out != "the audit trail is empty (<ROOT>/var/log/abox/admin.jsonl)\n" {
		t.Fatalf("an empty trail: exit %d %q %q", code, out, errOut)
	}
	for _, verb := range [][]string{{"standby", "on"}, {"standby", "off"}, {"standby", "on"}} {
		if code, _, errOut := run(t, root, map[string]string{"SUDO_USER": "admin"}, verb...); code != 0 {
			t.Fatalf("%s: %s", verb, errOut)
		}
	}
	code, out, errOut := run(t, root, nil, "audit", "-n", "2")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || len(lines) != 3 || !strings.HasPrefix(lines[0], "TIME (UTC)") ||
		!strings.Contains(lines[1], " cli ") || !strings.Contains(lines[1], " admin ") || !strings.Contains(lines[1], " standby.off ") ||
		!strings.Contains(lines[2], " standby.on ") || !strings.Contains(lines[2], " ok") {
		t.Fatalf("audit -n 2: exit %d\n%s%s", code, out, errOut)
	}
	code, out, _ = run(t, root, nil, "audit", "--json")
	var trail daemon.Trail
	if err := json.Unmarshal([]byte(out), &trail); err != nil || code != 0 || len(trail.Entries) != 3 || trail.Entries[0].Op != "standby.on" ||
		trail.Entries[1].Op != "standby.off" || trail.File != "<ROOT>/var/log/abox/admin.jsonl" {
		t.Errorf("audit --json: exit %d %v %+v", code, err, trail)
	}
	for _, n := range []string{"0", "1001", "-1"} {
		if code, _, errOut := run(t, root, nil, "audit", "-n", n); code != 2 || !strings.Contains(errOut, "-n takes a number of lines from 1 to 1000") {
			t.Errorf("-n %s: exit %d %q", n, code, errOut)
		}
	}
}

func TestAuditNamesTheArgumentsAndTheSession(t *testing.T) {
	trail := daemon.Trail{AuditList: ops.AuditList{File: "f", Entries: []ops.AuditEntry{{
		TS: "2026-11-18T01:02:03.456Z", Op: "provider.login", Via: "web", Actor: ops.AuditActor{Session: "ab12"},
		Args: map[string]any{"provider": "deepseek", "a": 1}, Outcome: "failed", Detail: "the key was refused",
	}}}}
	var out strings.Builder
	trail.Human(&out, nil)
	want := "2026-11-18 01:02:03  web  session ab12  provider.login  failed   a=1 provider=deepseek the key was refused"
	if !strings.Contains(out.String(), want) {
		t.Errorf("got:\n%s\nwant a line:\n%s", out.String(), want)
	}
}
