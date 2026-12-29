package ext

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract"
)

var registry = filepath.Join("..", "..", "..", contract.RegistryDir)

func contractsProblems(t *testing.T, old, new string) string {
	t.Helper()
	data := `{"id": "serves", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"api": {"run": ["/usr/bin/api"]}, "tick": {"run": ["/usr/bin/true"], "type": "oneshot"},
    "watch": {"run": ["/usr/bin/watch"], "as": "agents"}},
  "provides": {"trigger@1": {"service": "api"}, "repo-host@1": {"service": "api"}}}`
	if !strings.Contains(data, old) {
		t.Fatalf("%q is not in the manifest", old)
	}
	m, err := Parse([]byte(strings.Replace(data, old, new, 1)), "serves")
	if err != nil {
		return err.Error()
	}
	return strings.Join(m.Check("serves", func(string) bool { return true }), "\n")
}

// mem: repo-host@1's provide, then memory@1 by service.
func mem(service string) string {
	return `"repo-host@1": {"service": "api"}, "memory@1": {"service": ` + service + `}`
}

func TestTheProvidesKeyChecks(t *testing.T) {
	if got := contractsProblems(t, "", ""); got != "" {
		t.Fatalf("a valid manifest: %s", got)
	}
	// a oneshot stays active: what compose up -d started serves the URL
	if got := contractsProblems(t, `"repo-host@1": {"service": "api"}`, mem(`"tick", "url": "http://127.0.0.1:8080"`)); got != "" {
		t.Fatalf("a oneshot provider: %s", got)
	}
	if got := contractsProblems(t, `"tick": {"run": ["/usr/bin/true"]`, `"tick": {"run": ["/usr/bin/true", "{{provides.repo-host@1}}"]`); got != "" {
		t.Fatalf("a oneshot that names a socket's endpoint: %s", got)
	}
	m, err := Parse([]byte(`{"id": "serves", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"tick": {"run": ["/usr/bin/true", "{{provides.memory@1}}"], "type": "oneshot"}},
  "provides": {"memory@1": {"service": "tick", "url": "http://127.0.0.1:8080"}}}`), "serves")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.Check("serves", func(string) bool { return true }), "\n"); !strings.Contains(got,
		"{{provides.memory@1}}: memory@1's endpoint is its URL (provides.memory@1.url), no socket") {
		t.Fatalf("{{provides.K}} of a URL provider: %s", got)
	}
	for _, c := range []struct{ name, old, new, want string }{
		{"a provided name without its major", `"trigger@1": {"service": "api"}`, `"events": {"service": "api"}`,
			`provides: contract name "events" is not NAME@MAJOR`},
		{"a namespaced name", `"trigger@1": {"service": "api"}`, `"acme/search@1": {"service": "api"}`,
			`provides: contract name "acme/search@1": "acme/search" is not lowercase letters and digits`},
		{"no service", `"trigger@1": {"service": "api"}`, `"trigger@1": {}`, "provides.trigger@1.service is empty"},
		{"a service it has not", `"trigger@1": {"service": "api"}`, `"trigger@1": {"service": "nope"}`,
			`provides.trigger@1.service "nope" is not one of the extension's services`},
		{"an agents' service", `"trigger@1": {"service": "api"}`, `"trigger@1": {"service": "watch"}`,
			"provides.trigger@1.service: watch is an agents' service, but a provider must be a system service, which systemd hands the contract's socket"},
		{"a service named as a contract's socket", `"tick": {`, `"trigger-1": {`,
			"services.trigger-1: its unit has the same name as trigger@1's socket (abox-serves-trigger-1). Rename the service"},
		// memory@1 is served on a URL from a oneshot (a sandboxed service cannot listen on the loopback); trigger@1 and
		// repo-host@1 on a socket from a long-running service
		{"a oneshot provider of a socket's contract", `"trigger@1": {"service": "api"}`, `"trigger@1": {"service": "tick"}`,
			"provides.trigger@1.service: tick is a oneshot service, with no process to hand trigger@1's socket to. Provide it from a long-running service"},
		{"a URL for a socket's contract", `"trigger@1": {"service": "api"}`, `"trigger@1": {"service": "api", "url": "http://127.0.0.1:8080"}`,
			"provides.trigger@1.url: trigger@1 is served on the socket systemd holds for its provider, never on a URL"},
		{"memory@1 from a long-running service", `"repo-host@1": {"service": "api"}`, mem(`"api", "url": "http://127.0.0.1:8080"`),
			"provides.memory@1.service: api is a long-running service, which abox's sandbox keeps off the box's loopback, where memory@1 is served"},
		{"memory@1 on a socket", `"repo-host@1": {"service": "api"}`, mem(`"api"`),
			"provides.memory@1.service: api is a long-running service, which abox's sandbox keeps off the box's loopback"},
		{"memory@1 with no URL", `"repo-host@1": {"service": "api"}`, mem(`"tick"`),
			"provides.memory@1.url is missing. memory@1 is served on the box's loopback, so give the URL that tick serves on"},
		{"a URL off the loopback", `"repo-host@1": {"service": "api"}`, mem(`"tick", "url": "http://0.0.0.0:8080"`),
			"provides.memory@1.url must be http://127.0.0.1:PORT"},
		{"a URL with a path", `"repo-host@1": {"service": "api"}`, mem(`"tick", "url": "http://127.0.0.1:8080/api"`),
			"provides.memory@1.url must be http://127.0.0.1:PORT"},
		{"a URL of no option", `"repo-host@1": {"service": "api"}`, mem(`"tick", "url": "http://127.0.0.1:{{options.port}}"`),
			"provides.memory@1.url: {{options.port}} names no option"},
		{"a URL of another placeholder", `"repo-host@1": {"service": "api"}`, mem(`"tick", "url": "http://127.0.0.1:{{agents.uid}}"`),
			"provides.memory@1.url must be http://127.0.0.1:PORT"},
		// every provided contract's /health is asked: no key names one
		{"health is no key", `"provides"`, `"health": {"provides": "trigger@1"}, "provides"`, `health: unknown key`},
		{"uses is no key", `"provides"`, `"uses": {"memory@1": {}}, "provides"`, `uses: unknown key`},
		// run-state@1 is the core's: an extension consumes it and never provides it
		{"the core's contract", `"repo-host@1": {"service": "api"}`, `"run-state@1": {"service": "api"}`,
			"provides.run-state@1: run-state@1 is the core's own contract (agentd provides it). An extension consumes it, with consumes.run-state@1, and never provides it"},
		{"contracts is no key", `"provides"`, `"contracts": {"acme/search@1": "c.json"}, "provides"`, `contracts: unknown key`},
	} {
		if got := contractsProblems(t, c.old, c.new); !strings.Contains(got, c.want) {
			t.Errorf("%s: Check says %q, want %q", c.name, got, c.want)
		}
	}
}

func TestKnownContracts(t *testing.T) {
	reads := 0
	read := func(name string) ([]byte, error) { reads++; return os.ReadFile(name) }
	lookup := KnownContracts(read, registry)
	for _, c := range []struct{ name, want string }{
		{"trigger@1", ""},
		{"trigger@1", ""}, // read once
		{"repo-host@1", ""},
		{"notes@1", "notes@1 is not one of abox's contracts (no contracts/notes@1 in its registry)"},
		{"acme/search@1", `contract name "acme/search@1"`},
		{"Echo@1", `contract name "Echo@1"`},
	} {
		got, err := lookup(c.name)
		switch {
		case c.want == "" && (err != nil || got.Name.String() != c.name):
			t.Errorf("%s: %v %v", c.name, got, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if reads != 3 {
		t.Errorf("%d reads of the registry, want 3 (trigger@1 once, repo-host@1, notes@1)", reads)
	}
}

// One lookup serves concurrent callers (the race build checks its cache).
func TestKnownContractsIsSafeForConcurrentLookups(t *testing.T) {
	t.Parallel()
	lookup := KnownContracts(os.ReadFile, registry)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for _, name := range []string{"trigger@1", "repo-host@1", "notes@1"} {
				_, _ = lookup(name)
			}
		})
	}
	wg.Wait()
	if c, err := lookup("trigger@1"); err != nil || c.Name.String() != "trigger@1" {
		t.Errorf("trigger@1: %v %v", c, err)
	}
}

// The schema's name pattern matches contract.ParseName but for a NAME over 32 characters (ParseName alone bounds it).
func TestTheContractNamePatternIsParseNames(t *testing.T) {
	long := strings.Repeat("a", 32)
	for _, s := range []string{"echo@1", "memory@1", "x@1", long + "@1", "a-b-c@12", "a1b2@3", "echo", "echo@0", "echo@01",
		"echo@1000", "Echo@1", "echo@1 ", "a--b@1", "a-@1", "-a@1", "1a@1", "acme/search@1", "a/b/c@1", "/a@1", "a@", "@1",
		"a@1@1", "a_b@1", long + "a@1", "é@1", "a@1\n"} {
		_, err := contract.ParseName(s)
		body, _, _ := strings.Cut(s, "@")
		tooLong := err != nil && len(body) > 32 // a NAME over 32: ParseName's alone
		if got := box.ContractName.MatchString(s); got != (err == nil) && !(got && tooLong) {
			t.Errorf("%q: ContractName says %v, ParseName %v", s, got, err)
		}
	}
}

// A service as the agents provides only a contract whose provider runs as the agents (agent-harness@1): rendered as a
// system unit run by them, handed the socket. Elsewhere the shape is refused.
func TestAnAgentsProviderIsTheRegistrysToAllow(t *testing.T) {
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	in := RenderInput{Values: Values{Home: "/srv/abox-agent", UID: "1001"}, Tree: "/opt/abox",
		Agents: AgentsAccount{User: "abox-agent", Group: "abox-agent", Path: []string{"/opt/abox/tools/serves/1/serves"},
			AdminHome: "/home/admin", Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}}}
	allowed := 0
	for _, e := range entries {
		k := e.Name()
		if !e.IsDir() || k == "lib" {
			continue
		}
		t.Run(k, func(t *testing.T) {
			c, err := contract.Load(os.ReadFile, registry, k)
			if err != nil {
				t.Fatal(err)
			}
			m, err := Parse([]byte(`{"id": "claude-code", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"harness": {"run": ["/usr/bin/harness", "{{provides.`+k+`}}"], "as": "agents"}},
  "provides": {"`+k+`": {"service": "harness"}}}`), "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			m.Origin = OriginAbox // a release's own: only a trusted extension provides an agents' contract
			problems := strings.Join(m.Check("claude-code", func(string) bool { return true }), "\n")
			if c.IsCore() { // no extension provides the core's contract
				if want := "provides." + k + ": " + k + " is the core's own contract"; !strings.Contains(problems, want) {
					t.Errorf("Check says %q, want %q", problems, want)
				}
				return
			}
			if c.ProviderAccount != contract.AgentsAccount {
				if want := "provides." + k + ".service: harness is an agents' service"; !strings.Contains(problems, want) {
					t.Errorf("Check says %q, want %q", problems, want)
				}
				return
			}
			allowed++
			if problems != "" {
				t.Fatalf("an agents' provider of %s: %s", k, problems)
			}
			slug := c.Name.Slug()
			units, err := m.RenderAll(in)
			if err != nil {
				t.Fatal(err)
			}
			service := strings.Split(units["abox-claude-code-harness.service"], "\n")
			for _, line := range []string{"User=abox-agent", "Group=abox-harness-claude-code", "SupplementaryGroups=abox-agent",
				`ExecStart=/usr/bin/harness "/run/claude-code/contracts/` + slug + `.sock"`,
				`Environment="HOME=/srv/abox-agent"`,
				`Environment="PATH=/opt/abox/tools/serves/1/serves:/opt/abox/bin:/opt/abox/node/current/bin:/usr/local/bin:/usr/bin:/bin"`,
				"Sockets=abox-claude-code-" + slug + ".socket", "RuntimeDirectory=claude-code"} {
				if !slices.Contains(service, line) {
					t.Errorf("the service has no %q:\n%s", line, units["abox-claude-code-harness.service"])
				}
			}
			// it starts on use: its socket starts it, nothing enables it
			if slices.Contains(service, "[Install]") || !m.OnUseUnit("abox-claude-code-harness.service") || slices.Contains(m.StartedUnits(), "") {
				t.Errorf("the service is enabled or not on use:\n%s", units["abox-claude-code-harness.service"])
			}
			if socket := units["abox-claude-code-"+slug+".socket"]; !strings.Contains(socket, "SocketGroup=abox-"+slug+"\n") {
				t.Errorf("no socket in the group abox-%s:\n%s", slug, socket)
			}
			if agents, err := m.RenderAgents(in); err != nil || len(agents) != 0 || len(m.AgentsServiceUnits()) != 0 {
				t.Errorf("a user unit for the provider: %v %v %v", agents, m.AgentsServiceUnits(), err)
			}
			if got := m.StartedUnits(); !slices.Equal(got, []string{"abox-claude-code-" + slug + ".socket", "abox-claude-code-harness.service"}) {
				t.Errorf("started %q", got)
			}
		})
	}
	if allowed != 1 {
		t.Errorf("%d contracts take an agents' provider, want 1 (agent-harness@1)", allowed)
	}
}
