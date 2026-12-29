package ext

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
)

// consumesProblems: contractsProblems's manifest consuming run-state@1 from api, old replaced by new.
func consumesProblems(t *testing.T, old, new string) string {
	t.Helper()
	const consumes = `"provides": {"trigger@1": {"service": "api"}, "repo-host@1": {"service": "api"}}`
	return contractsProblems(t, consumes, strings.Replace(consumes+`, "consumes": {"run-state@1": {"service": "api"}}`, old, new, 1))
}

func TestTheConsumesKeyChecks(t *testing.T) {
	if got := consumesProblems(t, "", ""); got != "" {
		t.Fatalf("a valid consumer: %s", got)
	}
	for _, c := range []struct{ name, old, new, want string }{
		{"an unknown contract", `"run-state@1": {"service": "api"}`, `"run-state@9": {"service": "api"}`,
			"consumes: run-state@9 is not one of abox's contracts"},
		{"an extension's contract", `"run-state@1": {"service": "api"}`, `"trigger@1": {"service": "api"}`,
			"consumes.trigger@1: an extension provides trigger@1, for the core to use. An extension consumes only the core's own contracts: run-state@1"},
		{"no service", `"run-state@1": {"service": "api"}`, `"run-state@1": {"service": ""}`,
			"consumes.run-state@1.service is empty"},
		{"a missing service", `"run-state@1": {"service": "api"}`, `"run-state@1": {"service": "nope"}`,
			`consumes.run-state@1.service "nope" is not one of the extension's services`},
		{"a oneshot", `"run-state@1": {"service": "api"}`, `"run-state@1": {"service": "tick"}`,
			"consumes.run-state@1.service: tick is a oneshot service, gone once it has started"},
		{"an agents' service", `"run-state@1": {"service": "api"}`, `"run-state@1": {"service": "watch"}`,
			"consumes.run-state@1.service: watch is an agents' service, which never joins the contract's group"},
		{"a bad name", `"run-state@1": {"service": "api"}`, `"run-state": {"service": "api"}`, "consumes"},
		{"an unknown key", `"run-state@1": {"service": "api"}`, `"run-state@1": {"service": "api", "socket": "x"}`,
			"consumes.run-state@1.socket: unknown key"},
	} {
		if got := consumesProblems(t, c.old, c.new); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTheCoreSocketAndItsVariable(t *testing.T) {
	if got := CoreSocket("run-state@1"); got != "/run/abox-svc/run-state-1/core.sock" {
		t.Errorf("CoreSocket = %q", got)
	}
	if got := ConsumeEnv("run-state@1"); got != "ABOX_CONSUME_RUN_STATE_1" {
		t.Errorf("ConsumeEnv = %q", got)
	}
}

// The consuming service alone gets the contract's group, its folder bound read-only and the socket's variable; a
// consumed contract's risk is the contract's consume risk, low: listed on the consent, not among the reasons.
func TestOnlyTheConsumingServiceReachesTheCoreSocket(t *testing.T) {
	m, in := renderManifest(t, renderCase) // its own service svc-case consumes run-state@1
	units, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	agents, err := m.RenderAgents(in)
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(units, agents)
	if len(units) != 3 {
		t.Fatalf("units %d", len(units))
	}
	for unit, text := range units {
		consumer := unit == "abox-svc-case.service"
		for _, line := range []string{"\nSupplementaryGroups=abox-run-state-1\n", " -/run/abox-svc/run-state-1\n",
			"\nEnvironment=\"ABOX_CONSUME_RUN_STATE_1=/run/abox-svc/run-state-1/core.sock\"\n"} {
			if strings.Contains(text, line) != consumer {
				t.Errorf("%s: has %q %v", unit, line, !consumer)
			}
		}
	}
	if r := m.Risk(BinaryContracts()); r.Level != RiskLow || len(r.Reasons) != 0 {
		t.Errorf("risk %+v", r)
	}
	if got := m.ConsumeLines(BinaryContracts()); !slices.Equal(got, []string{"run-state@1: reads the box's runs: their repositories, threads, phases and times"}) {
		t.Errorf("ConsumeLines = %q", got)
	}
}

// A root service consumes too: root needs no group, only the folder bound and the variable.
func TestARootConsumerHasNoGroup(t *testing.T) {
	m, in := renderManifest(t, `{"id": "reads", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"api": {"run": ["/usr/bin/api"], "as": "root"}}, "consumes": {"run-state@1": {"service": "api"}}}`)
	units, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	text := units["abox-reads-api.service"]
	if strings.Contains(text, "SupplementaryGroups=") || !strings.Contains(text, " -/run/abox-svc/run-state-1\n") ||
		!strings.Contains(text, "ABOX_CONSUME_RUN_STATE_1=/run/abox-svc/run-state-1/core.sock") {
		t.Errorf("a root consumer's unit:\n%s", text)
	}
}

// An agents' provider never reaches a core socket: should a manifest that skipped the check name one as a consumer, its
// unit still gets no group and no variable of the contract (the agents' account is in no group).
func TestAnAgentsProviderNeverReachesACoreSocket(t *testing.T) {
	data, err := os.ReadFile("../../../extensions/opencode/extension.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(data, "opencode")
	if err != nil {
		t.Fatal(err)
	}
	m.Origin, m.Dir = OriginAbox, "/opt/abox/extensions/opencode"
	var provider string
	for name := range m.Services {
		if m.agentsProvider(name) {
			provider = name
		}
	}
	if provider == "" {
		t.Fatal("opencode has no agents' provider")
	}
	m.Consumes = map[string]Consume{"run-state@1": {Service: provider}}
	units, err := m.RenderAll(RenderInput{Values: Values{Home: "/home/abox", UID: "1001"}, Tree: "/opt/abox", Credstore: "/etc/credstore.encrypted",
		Agents: AgentsAccount{User: "abox-agent", Group: "abox-agent", AdminHome: "/home/admin",
			Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}},
		Sealed: func(string) bool { return true }, HarnessKeys: []string{"provider_deepseek"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(units) == 0 {
		t.Fatal("no unit")
	}
	for unit, text := range units {
		if strings.Contains(text, "abox-run-state-1") || strings.Contains(text, "ABOX_CONSUME_") {
			t.Errorf("%s reaches the core socket:\n%s", unit, text)
		}
	}
}
