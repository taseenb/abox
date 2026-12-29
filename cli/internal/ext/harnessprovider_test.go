package ext

import (
	"strings"
	"testing"
)

// agent-harness@1's provider is an agents' service, and its /run/ID is its own.

func harnessCase(t *testing.T, services string) []string {
	return harnessCaseOf(t, "opencode", services)
}

func harnessCaseOf(t *testing.T, id, services string) []string {
	return harnessCaseFrom(t, id, OriginAbox, services)
}

func harnessCaseFrom(t *testing.T, id, origin, services string) []string {
	t.Helper()
	m, err := Parse([]byte(`{"id": "`+id+`", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {`+services+`},
  "provides": {"agent-harness@1": {"service": "harness"}}}`), id)
	if err != nil {
		t.Fatal(err)
	}
	m.Origin = origin
	return m.Check(id, func(string) bool { return true })
}

// Only a trusted extension (origin abox) provides agent-harness@1: its unit runs as the agents with the provider keys.
// The origin matters, not the id.
func TestOnlyATrustedExtensionProvidesAgentHarness(t *testing.T) {
	const svc = `"harness": {"run": ["/usr/bin/harness"], "as": "agents"}`
	for _, id := range []string{"serves", "claude-code", "opencode"} {
		for _, origin := range []string{OriginOutside, ""} {
			got := strings.Join(harnessCaseFrom(t, id, origin, svc), "\n")
			if want := "provides.agent-harness@1: only a trusted extension (one of the release's, origin abox) can provide it"; !strings.Contains(got, want) {
				t.Errorf("%s from %q: got %q, want %q", id, origin, got, want)
			}
		}
		if got := harnessCaseOf(t, id, svc); len(got) > 0 {
			t.Errorf("%s, trusted: %q", id, got)
		}
	}
}

func TestAHarnessProviderRunsAsTheAgents(t *testing.T) {
	for _, as := range []string{`"as": "own"`, `"as": "root"`} {
		got := strings.Join(harnessCase(t, `"harness": {"run": ["/usr/bin/harness"], `+as+`}`), "\n")
		if want := "provides.agent-harness@1.service: harness is not an agents' service, but agent-harness@1's provider runs as the agents (as: agents)"; !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", as, got, want)
		}
	}
	if got := harnessCase(t, `"harness": {"run": ["/usr/bin/harness"], "as": "agents"}`); len(got) > 0 {
		t.Errorf("an agents' provider: %q", got)
	}
}

func TestAHarnessProvidersRunDirIsItsOwn(t *testing.T) {
	got := strings.Join(harnessCase(t, `"harness": {"run": ["/usr/bin/harness"], "as": "agents"}, "side": {"run": ["/usr/bin/side"], "as": "own"}`), "\n")
	if want := "services.side: the service's /run/opencode (RuntimeDirectory=opencode) belongs to the agents' provider harness. An extension with an agents' provider has no service of its own"; !strings.Contains(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
