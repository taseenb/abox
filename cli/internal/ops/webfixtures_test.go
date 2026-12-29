package ops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/diag"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/journal"
)

// The web's fixtures are JSON of these Go types, so a field renamed here fails the web's tsc. ABOX_GOLDEN_UPDATE=1
// writes them.
func TestTheWebsFixturesAreTheGoTypes(t *testing.T) {
	t.Parallel()
	entry := func(seq, pid, priority int, unit, ident, message string) journal.Entry {
		return journal.Entry{
			Cursor:   fmt.Sprintf("s=0a1b2c3d4e5f;i=%x;b=99aa01;m=2c4f;t=6439a1c2e1d40;x=7d1e%x", seq, seq),
			Time:     fmt.Sprintf("2026-11-18T10:00:%02d.250000Z", seq),
			Unit:     unit,
			Ident:    ident,
			PID:      pid,
			Priority: priority,
			Message:  message,
		}
	}
	read := JournalRead{Entries: []journal.Entry{
		entry(1, 812, 6, "agentd", "agentd-wrapper", "poll: 3 repositories, 0 new mentions"),
		entry(2, 905, 4, "opencode", "opencode-server-wrapper", "provider answered 429: retrying in 8s"),
		entry(3, 640, 3, "web", "web-wrapper", "request failed: the admin helper cannot be reached (ENOENT)"),
		entry(4, 1, 6, "agentd", "systemd", "abox-agentd.service: Consumed 1.204s CPU time."),
	}}
	read.Cursor = read.Entries[len(read.Entries)-1].Cursor
	report := diag.Checkup{Checks: []diag.Check{
		{Status: diag.StatusOK, Name: "agentd service", Detail: "active (running)"},
		{Status: diag.StatusOK, Name: "agents account", Detail: "abox-agent exists, no sudo"},
		{Status: diag.StatusWarn, Name: "disk space", Detail: "12% free on /var/lib/abox"},
		{Status: diag.StatusFail, Name: "GitHub credential", Detail: "the App's key is refused: 401 Bad credentials"},
		{Status: diag.StatusPlan, Name: "backup", Detail: "the first backup runs at 03:30"},
		{Status: diag.StatusOK, Name: "provider deepseek", Detail: "the key answers"},
	}}.Report()
	importPlan := ImportPlan{Repo: "acme/api", Digest: "9f2c4e1a" + strings.Repeat("0b", 28), Entries: []ImportEntry{
		{Name: "STRIPE_SECRET_KEY", Line: 2, Class: "secret", Hosts: []string{"api.stripe.com"}, Reason: "Stripe's key"},
		{Name: "STRIPE_PUBLISHABLE_KEY", Line: 3, Class: "plain", Reason: "Stripe's setting, not a secret"},
		{Name: "NODE_ENV", Line: 4, Class: "skip", Replaces: true,
			Reason: "abox does not know it: choose plain for a value the agents may read, secret for one sent to its hosts only"},
		{Name: "OPENCODE_PORT", Line: 6, Class: "skip", Hard: true,
			Reason: "OPENCODE_PORT is reserved: abox and the agents' tools rely on it"},
	}, Problems: []ImportProblem{{Line: 5, Problem: "not a NAME=value line"}}}
	deployedText := "{\n  \"schema_version\": 4,\n  \"admin_user\": \"charlie\",\n  \"repos\": [],\n  \"limits\": { \"max_fix_loops\": 2 }\n}\n"
	state, diff := apply.Compare("/etc/abox/config.json", "/home/charlie/.abox/config.json", []byte(deployedText),
		[]byte(strings.Replace(deployedText, `"max_fix_loops": 2`, `"max_fix_loops": 3`, 1)), true)
	deployed := ConfigDeployed{Text: deployedText, Digest: digestOf([]byte(deployedText)), File: "/etc/abox/config.json",
		Mtime: "2026-11-17T09:00:00Z", State: state, Diff: diff}
	extList, updatePlan, readdPlan := outsideFixtures()
	stagePlan := stageFixture()
	promptList, promptRead, agentRead, promptBackups, promptPlan := promptFixtures()
	logFile := func(name string, size int64, at string, latest bool) LogFile {
		return LogFile{Name: name, Kind: logKind(name), Size: size, Time: at, Latest: latest}
	}
	logList := &LogList{Dir: "/var/log/abox", Total: 350, Files: []LogFile{
		logFile("doctor-20261120T005139Z.log", 4592, "2026-11-20T00:51:40Z", true),
		logFile("admin.jsonl", 182044, "2026-11-20T00:49:12Z", false),
		logFile("upgrade-20261120T004512Z.log", 15969, "2026-11-20T00:46:03Z", true),
		logFile("install-20261119T221004Z.log", 2406, "2026-11-19T22:10:30Z", false),
		logFile("notes.txt", 12, "2026-11-01T09:00:00Z", false),
	}}
	logRead := &LogRead{LogFile: logList.Files[2], More: true, Lines: []string{
		"abox: upgrading 0.9.4 -> 0.10.0",
		"abox: the token in force: ghp_[MASKED]",
		"abox: config sync: Restarted: abox-agentd.service",
		"abox: upgraded to 0.10.0",
	}}
	cases := []struct {
		name string
		v    any
	}{
		{"journal-read.json", read},
		{"doctor-report.json", report},
		{"secret-import-plan.json", importPlan},
		{"config-deployed.json", deployed},
		{"ext-list.json", extList},
		{"ext-update-plan.json", updatePlan},
		{"ext-readd-plan.json", readdPlan},
		{"ext-stage-plan.json", stagePlan},
		{"prompts-list.json", promptList},
		{"prompt-read-correct.json", promptRead},
		{"prompt-read-reviewer.json", agentRead},
		{"prompt-backups.json", promptBackups},
		{"prompt-write-plan.json", promptPlan},
		{"logs-list.json", logList},
		{"logs-read.json", logRead},
		{"harness-status.json", harnessStatusFixture()},
		{"harness-signin.json", &HarnessSignin{ID: "claude-code", Name: "Claude", Signin: true, Exit: 0, Sealed: "",
			Output: `{"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty", "email": "dev@example.com", "orgName": "Acme", "subscriptionType": "max"}` + "\n"}},
	}
	for _, c := range cases {
		path := filepath.Join("..", "..", "testdata", "golden", "ops", c.name)
		got, err := json.MarshalIndent(c.v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := clitest.ReadGolden(t, path)
		if err != nil {
			t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
		}
		if string(got) != string(want) {
			t.Errorf("%s is not the Go types' JSON (ABOX_GOLDEN_UPDATE=1 go test ./internal/ops/ writes it):\n%s", path, got)
		}
	}
}

func outsideFixtures() (*ExtList, *ExtUpdatePlan, *Planned) {
	yes, no := true, false
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	// an icon's data URL (ext.IconURL), cut to the PNG's signature: the web's tests draw it as it is
	const icon = "data:image/png;base64,iVBORw0KGgo="
	list := &ExtList{File: "/home/charlie/.abox/config.json", Extensions: []ExtEntry{
		{Entry: extflow.Entry{ID: "docker", Name: "Docker", Description: "Docker for the agents' runs.", Version: "1.0.0",
			Installed: "1.0.0", Status: "installed", Configured: &yes, Origin: ext.OriginAbox}, Options: map[string]ext.Option{}, Icon: icon},
		{Entry: extflow.Entry{ID: "pgvector", Name: "pgvector", Description: "Postgres with pgvector for the agents' tests.",
			Version: "1.2.0", Installed: "1.2.0", Status: "installed", Configured: &yes, Origin: ext.OriginOutside,
			Source: &extflow.EntrySource{Kind: "git", Location: "https://github.com/acme/abox-pgvector", Ref: "v1.2.0",
				Commit: "3f9c2e1a7b4d5c6e8f90a1b2c3d4e5f6a7b8c9d0", Digest: digest("a"), AddedAt: "2026-11-18T09:30:00Z", Via: "web"}},
			Options: map[string]ext.Option{}, Icon: icon, Ops: []ExtEntryOp{
				{Name: "pgvector.connect_cloud", Summary: "Connect a hosted Postgres in your browser.", Write: true, Sensitive: true, Handoff: true,
					Args: map[string]ext.OpArg{"region": {Type: "string", Description: "The hosted database's region.", Enum: []string{"eu", "us"}}}},
				{Name: "pgvector.create_db", Summary: "Create a database for the agents' tests.", Write: true, Args: map[string]ext.OpArg{
					"name":      {Type: "string", Description: "The database's name.", Pattern: "^[a-z][a-z0-9_]{0,30}$", MaxLen: 31},
					"template":  {Type: "string", Description: "What it starts with.", Enum: []string{"empty", "vectors"}},
					"vector":    {Type: "boolean", Description: "Add the vector extension."},
					"keep_days": {Type: "number", Description: "Days its dumps are kept."}}},
				{Name: "pgvector.set_password", Summary: "Set the agents' database password.", Write: true, Sensitive: true,
					Args: map[string]ext.OpArg{"password": {Type: "secret", Description: "The new password.", MaxLen: 64}}},
				{Name: "pgvector.status", Summary: "Show the databases and their sizes.", Args: map[string]ext.OpArg{}},
			}},
		{Entry: extflow.Entry{ID: "notes", Name: "Notes", Description: "A notes service for the agents.", Version: "0.3.0",
			Configured: &no, Origin: ext.OriginOutside, Source: &extflow.EntrySource{Kind: "zip", Location: "notes-main.zip",
				Digest: digest("b"), AddedAt: "2026-11-17T16:00:00Z", Via: "cli"}}, Options: map[string]ext.Option{}},
		{Entry: extflow.Entry{ID: "scratch", Name: "Scratch", Version: "0.1.0", Configured: &no, Origin: ext.OriginOutside,
			Status: extflow.StatusBroken, Problem: "its tree changed since it was approved (its digest is not source.json's)",
			Source: &extflow.EntrySource{Kind: "dir", Location: "scratch", Digest: digest("c"), AddedAt: "2026-11-16T12:00:00Z", Via: "cli"}},
			Options: map[string]ext.Option{}},
	}}
	plan := func(lines []string) *apply.Plan {
		p := &apply.Plan{Source: "/home/charlie/.abox/config.json", BaseDigest: strings.Repeat("b", 64), Digest: strings.Repeat("d", 64),
			Valid: true, Problems: []box.Problem{}, Deployed: "/etc/abox/config.json", State: apply.PlanIdentical, Diff: []string{},
			Harness: apply.PlanHarness{ID: "opencode", State: apply.HarnessUnchanged, Dir: "/etc/abox/opencode", Lines: []string{}, Diff: []string{},
				Problems: []string{}}, Units: settledUnits(), Extensions: []ext.Change{}}
		p.Repos.Added, p.Repos.Removed = []string{}, []string{}
		p.Projects.Added, p.Projects.Removed, p.Projects.Changed = []string{}, []string{}, []string{}
		if lines != nil {
			p.Extensions = []ext.Change{{ID: "pgvector", Action: ext.ActionUpdate, Version: "1.3.0", Why: "version 1.2.0 -> 1.3.0", Lines: lines}}
		}
		return p
	}
	drops := []string{"- unit abox-pgvector-backup.timer", "= kept: /var/lib/pgvector/dumps, no longer declared"}
	update := &ExtUpdatePlan{Digest: digest("e") + ":" + strings.Repeat("f", 64), Consent: &extflow.Consent{OK: true, ID: "pgvector",
		Version: "1.3.0", Name: "pgvector", Description: "Postgres with pgvector for the agents' tests.",
		Source: &extflow.ConsentSource{Kind: "git", Location: "https://github.com/acme/abox-pgvector", Ref: "v1.3.0",
			Commit: "9d8c7b6a5f4e3d2c1b0a99887766554433221100"}, Digest: digest("e"), Staged: strings.Repeat("e", 64), Files: 6, Bytes: 4210,
		Icon: &extflow.ConsentIcon{Path: "icon.png", Bytes: 6144, Data: icon},
		AsRoot: &extflow.AsRoot{Packages: []string{}, Units: []extflow.ConsentUnit{}, Hooks: []string{"up"}, Files: []string{},
			Data: []string{"/var/lib/pgvector"}, Credentials: []string{}},
		Plan: plan(drops),
		Diff: &extflow.ConsentDiff{FromVersion: "1.2.0", FromDigest: digest("a"),
			Manifest: []string{"--- a/extension.json", "+++ b/extension.json", "@@ -8,3 +8,3 @@", `-  "version": "1.2.0"`, `+  "version": "1.3.0"`},
			Texts: []extflow.TextDiff{
				{Path: "hooks/up", Kind: "hook", Change: "changed", Diff: []string{"--- a/hooks/up", "+++ b/hooks/up", "@@ -2,2 +2,3 @@",
					" set -eu", "-createdb vectors", "+createdb vectors || true", "+psql vectors -c 'CREATE EXTENSION IF NOT EXISTS vector'"}},
				{Path: "systemd/abox-pgvector-backup.timer", Kind: "unit", Change: "removed", Diff: []string{
					"--- a/systemd/abox-pgvector-backup.timer", "+++ /dev/null", "@@ -1,2 +0,0 @@", "-[Timer]", "-OnCalendar=daily"}},
			},
			Files:          []extflow.FileChange{{Path: "README.md", Change: "changed", OldBytes: 812, NewBytes: 1290}, {Path: "docs/usage.md", Change: "added", NewBytes: 2048}},
			ServiceNetwork: extflow.Network{Old: true, New: false},
			Contracts:      []extflow.ContractChange{{Change: "added", Kind: "provides", Contract: "memory@1"}},
			Drops:          drops,
		}}}
	readd := &Planned{Plan: plan(nil), Digest: strings.Repeat("d", 64), Consent: &extflow.Consent{OK: true, ID: "notes",
		Version: "0.3.0", Name: "Notes", Description: "A notes service for the agents.",
		Source: &extflow.ConsentSource{Kind: "zip", Location: "notes-main.zip"}, Digest: digest("b"), Files: 5, Bytes: 10112,
		AsRoot: &extflow.AsRoot{Packages: []string{}, Units: []extflow.ConsentUnit{{Name: "abox-notes.service", User: "dynamic", Network: true}},
			UnitsNetwork: true, Hooks: []string{"up", "down"}, Files: []string{}, Data: []string{"/var/lib/notes"}, Credentials: []string{}},
		Agents: &extflow.ConsentAgents{Path: []string{}, Env: []string{"NOTES_URL=http://127.0.0.1:8700"}, Dirs: []string{},
			Prepare: []string{}, Skills: []string{"notes"}, Units: []string{}},
		Texts: []extflow.ConsentText{
			{Path: "systemd/abox-notes.service", Kind: "unit", Text: "[Service]\nExecStart=/usr/bin/notes serve\nDynamicUser=yes\n"},
			{Path: "hooks/up", Kind: "hook", Text: "#!/bin/sh\nset -eu\necho \"<b>notes</b>: up\"\n"},
		},
		Warnings: []string{"this box resolves names through 127.0.0.1, on its loopback, which the sandbox closes: the " +
			"extension's hooks and services with the network resolve no name (only systemd-resolved's 127.0.0.53 and 127.0.0.54 are open)"},
		Others: []extflow.ConsentFile{{Path: "lib/notes.min.js", Bytes: 48400, Text: true,
			Review: "a line of 48,211 characters"}, {Path: "skills/notes/<b>SKILL</b>.md", Bytes: 1312, Text: true}}}}
	return list, update, readd
}

func stageFixture() *ExtStagePlan {
	digest := "sha256:" + strings.Repeat("7", 64)
	p := &apply.Plan{Source: "/home/charlie/.abox/config.json", BaseDigest: strings.Repeat("b", 64), Digest: strings.Repeat("d", 64),
		Valid: true, Problems: []box.Problem{}, Deployed: "/etc/abox/config.json", State: apply.PlanChanged,
		Diff: []string{"--- /etc/abox/config.json", "+++ /home/charlie/.abox/config.json", "@@ -4,3 +4,4 @@", `   "extensions": {`,
			`+    "outside-hello": {},`, `     "docker": {}`},
		Harness: apply.PlanHarness{ID: "opencode", State: apply.HarnessUnchanged, Dir: "/etc/abox/opencode", Lines: []string{}, Diff: []string{},
			Problems: []string{}}, Units: settledUnits(),
		Extensions: []ext.Change{{ID: "outside-hello", Action: ext.ActionInstall, Version: "2.0.0", Why: "added",
			Lines: []string{"+ unit abox-outside-hello.service"}}}}
	p.Repos.Added, p.Repos.Removed = []string{}, []string{}
	p.Projects.Added, p.Projects.Removed, p.Projects.Changed = []string{}, []string{}, []string{}
	return &ExtStagePlan{Digest: digest + ":" + strings.Repeat("8", 64), Consent: &extflow.Consent{OK: true, ID: "outside-hello",
		Version: "2.0.0", Name: "Outside hello", Description: "The release smoke's outside extension: a service that says hello.",
		Source: &extflow.ConsentSource{Kind: "git", Location: "https://github.com/taseenb/abox-example-outside-hello", Ref: "v2.0.0",
			Commit: "5a1e2d3c4b5a69788796a5b4c3d2e1f0a9b8c7d6"}, Digest: digest, Staged: strings.Repeat("7", 64), Files: 5, Bytes: 2210,
		Icon: &extflow.ConsentIcon{Path: "icon.png", Bytes: 7619, Data: "data:image/png;base64,iVBORw0KGgo="},
		AsRoot: &extflow.AsRoot{Packages: []string{}, Units: []extflow.ConsentUnit{{Name: "abox-outside-hello.service", User: "dynamic"}},
			Hooks: []string{"up"}, Files: []string{}, Data: []string{}, Credentials: []string{}},
		Agents: &extflow.ConsentAgents{Path: []string{}, Env: []string{}, Dirs: []string{}, Prepare: []string{}, Skills: []string{"hello"},
			Units: []string{}},
		Texts: []extflow.ConsentText{
			{Path: "systemd/abox-outside-hello.service", Kind: "unit", Text: "[Service]\nExecStart=/bin/sh -c 'echo hello; sleep infinity'\nDynamicUser=yes\n"},
			{Path: "hooks/up", Kind: "hook", Text: "#!/bin/sh\nset -eu\necho \"<i>hello</i>: up\"\n"},
		},
		Others: []extflow.ConsentFile{{Path: "README.md", Bytes: 1290, Text: true}, {Path: "skills/hello/SKILL.md", Bytes: 512, Text: true}},
		Plan:   p}}
}

func promptFixtures() (*adminfiles.ListPrompts, *PromptText, *PromptText, *adminfiles.BackupList, *Planned) {
	item := func(name, state string, applied bool) adminfiles.Item {
		p, _ := box.PromptByName(name)
		return adminfiles.Item{Name: p.Name, Kind: p.Kind, Description: p.Description, State: state, Applied: applied}
	}
	warning := "run/build: the agent will no longer see " + box.PlaceholderWords["TESTS"] + ": {{TESTS}}"
	list := &adminfiles.ListPrompts{Source: "/home/charlie/.abox/prompts", Deployed: "/etc/abox/prompts", Prompts: []adminfiles.Item{
		item("run/triage", box.PromptStateDefault, true),
		item("run/build", box.PromptStateYours, true),
		item("run/correct", box.PromptStateChanged, true),
		item("agent/lead", box.PromptStateDefault, true),
		item("agent/builder", box.PromptStateUnknown, true),
		item("agent/reviewer", box.PromptStateYours, false),
		item("agent/triage", box.PromptStateDefault, true),
	}, Problems: []string{}, Warnings: []string{warning}}
	str := func(s string) *string { return &s }
	base := "Correct the {{CHANGE_WORD}} {{CHANGE}} on {{BRANCH}}.\n\n{{ISSUE_JSON}}\n\n{{FEEDBACK}}\n"
	def := "Correct the {{CHANGE_WORD}} {{CHANGE}} on {{BRANCH}} (base {{BASE}}).\n\n{{ISSUE_JSON}}\n\n{{FEEDBACK}}\n\nRun {{TESTS}}.\n"
	yours := "Correct the {{CHANGE_WORD}} {{CHANGE}} on {{BRANCH}}.\n\n{{ISSUE_JSON}}\n\nThe maintainers said:\n{{FEEDBACK}}\n"
	correct, _ := box.PromptByName("run/correct")
	read := &PromptText{Name: correct.Name, Kind: correct.Kind, Description: correct.Description, State: box.PromptStateChanged,
		Yours: str(yours), Base: str(base), Default: def, Digest: strings.Repeat("7", 64), Placeholders: []PromptPlaceholder{},
		Changed: apply.UnifiedDiff("/home/charlie/.abox/prompts/base/run/correct.md", "abox's default of run/correct",
			apply.TextLines([]byte(base)), apply.TextLines([]byte(def)))}
	for _, n := range correct.Placeholders {
		read.Placeholders = append(read.Placeholders, PromptPlaceholder{Name: n, Required: n == "ISSUE_JSON" || n == "FEEDBACK"})
	}
	reviewer, _ := box.PromptByName("agent/reviewer")
	agent := &PromptText{Name: reviewer.Name, Kind: reviewer.Kind, Description: reviewer.Description, State: box.PromptStateYours,
		Yours: str("You review the change.\n\nAlso read the tests.\n"), Base: str("You review the change.\n"),
		Default: "You review the change.\n", Digest: strings.Repeat("8", 64), Placeholders: []PromptPlaceholder{},
		FrontMatter: "---\ndescription: Reviews the change before it is delivered\nmode: subagent\npermission:\n  edit: deny\n---\n"}
	backups := &adminfiles.BackupList{Name: correct.Name, Dir: "/home/charlie/.abox/backups/prompts", Backups: []adminfiles.Backup{
		{Stamp: "20261119T213000.000Z", Bytes: 812, Base: true},
		{Stamp: "20261118T090000.000Z", Bytes: 640, Base: false},
	}}
	plan := &apply.Plan{Source: "/home/charlie/.abox/config.json", BaseDigest: strings.Repeat("b", 64), Digest: strings.Repeat("d", 64),
		Valid: true, Problems: []box.Problem{}, Deployed: "/etc/abox/config.json", State: apply.PlanIdentical, Diff: []string{},
		Prompts: &apply.PlanPrompts{Source: "/home/charlie/.abox/prompts", Present: true, Warnings: []string{warning},
			Changes: []apply.PlanPrompt{
				{Op: "~", Name: "run/correct", Diff: apply.UnifiedDiff("/etc/abox/prompts/run/correct.md", "/home/charlie/.abox/prompts/run/correct.md",
					apply.TextLines([]byte(yours)), apply.TextLines([]byte(yours+"Be brief.\n"))), More: 0},
				{Op: "~", Name: "agent/builder", BaseOnly: true, Diff: []string{}},
			}},
		Harness: apply.PlanHarness{ID: "opencode", State: apply.HarnessUnchanged, Dir: "/etc/abox/opencode", Lines: []string{}, Diff: []string{},
			Problems: []string{}}, Units: mixedUnits(), Extensions: []ext.Change{}}
	plan.Repos.Added, plan.Repos.Removed = []string{}, []string{}
	plan.Projects.Added, plan.Projects.Removed, plan.Projects.Changed = []string{}, []string{}, []string{}
	return list, read, agent, backups, &Planned{Plan: plan, Digest: strings.Repeat("d", 64)}
}

// settledUnits: a plan's units that do nothing (the core's three).
func settledUnits() []apply.UnitAction {
	var out []apply.UnitAction
	for _, u := range []string{"abox-opencode.service", "abox-agentd.service", "abox-web.service"} {
		out = append(out, apply.UnitAction{Unit: u, Action: apply.ActionNone, Why: []string{}})
	}
	return out
}

// mixedUnits: a plan's units of each kind the views draw: a restart owed to the runs in flight, a reload, no change.
func mixedUnits() []apply.UnitAction {
	out := settledUnits()
	out[0] = apply.UnitAction{Unit: "abox-opencode.service", Action: apply.ActionOwed, Why: []string{"opencode.jsonc"}, Runs: 2}
	out[1] = apply.UnitAction{Unit: "abox-agentd.service", Action: apply.ActionReload, Why: []string{"limits.max_parallel_runs"}}
	return out
}

// harnessStatusFixture: harness.status with two harnesses: OpenCode the default, idle, on a sealed key; Claude beside
// it on a sign-in, its service active (its memory said), its server active, a pin not the one installed, a run in flight
// and a provider with no key.
func harnessStatusFixture() *diag.HarnessStatus {
	unit := func(name, state string) diag.HarnessUnit { return diag.HarnessUnit{Unit: name, State: state} }
	return &diag.HarnessStatus{Default: "opencode", Harnesses: []diag.HarnessState{
		{ID: "opencode", Name: "OpenCode", Default: true, Version: "1.4.2",
			Pins: []diag.HarnessPin{{Name: "opencode-linux-arm64", Version: "1.0.150", Installed: "1.0.150", Pinned: true}},
			Models: []diag.StatusRole{{Role: "default", Ref: "deepseek/deepseek-v4-flash", Key: "sealed"},
				{Role: "lead", UsesDefault: true}, {Role: "reviewer", Ref: "deepseek/deepseek-v4-pro", Variant: "high", Key: "sealed"}},
			Credential: &diag.StatusAuth{Mode: "keys", Providers: []string{"deepseek"}}, MissingKeys: []string{},
			Service: unit("abox-opencode.service", "idle"), Server: unit("abox-dev-opencode.service", "inactive"),
			Runs: diag.HarnessRuns{EndedToday: 3, SpendToday: 0.42}, Plugins: []string{"hindsight"},
			MCPServers: []string{"hindsight"}, Unwired: []string{}},
		{ID: "claude-code", Name: "Claude", Version: "1.2.0",
			Pins: []diag.HarnessPin{{Name: "@anthropic-ai/claude-code", Version: "2.1.3", Installed: "2.1.1"}},
			Models: []diag.StatusRole{{Role: "default", Ref: "anthropic/claude-sonnet-5-5", Key: "sign-in"},
				{Role: "triage", Ref: "openai/gpt-6-mini", Key: "missing"}},
			Credential: &diag.StatusAuth{Mode: "sign-in"}, MissingKeys: []string{"openai"},
			Signin:   &diag.SigninEnd{State: "until", EndsAt: "2027-01-01T08:00:00Z"},
			Service:  diag.HarnessUnit{Unit: "abox-claude-code.service", State: "active", MemoryBytes: 327155712},
			Server:   unit("abox-dev-claude-code.service", "active"),
			Sessions: 1, Runs: diag.HarnessRuns{Running: 1, SpendToday: 1.5}, Plugins: []string{},
			MCPServers: []string{"hindsight"}, Unwired: []string{"memory"}},
	}}
}
