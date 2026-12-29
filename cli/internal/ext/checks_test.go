package ext

import (
	"strings"
	"testing"
)

func probeProblems(t *testing.T, checks string) string {
	t.Helper()
	data := `{"id": "case-probe", "version": "1.0.0", "name": "Probe case", "description": "Checks.",
  "options": {"port": {"type": "number", "default": 8080, "description": "A port."}},
  "checks": ` + checks + `}`
	m, err := Parse([]byte(data), "case-probe")
	if err != nil {
		return err.Error()
	}
	return strings.Join(m.Check("case-probe", func(string) bool { return true }), "\n")
}

func TestACheckIsACommand(t *testing.T) {
	good := `[{"command": ["{{node}}", "-e", "1"], "timeout": 5}, {"command": ["/usr/bin/true"], "reads": ["~/.config/x.json"]}]`
	if got := probeProblems(t, good); got != "" {
		t.Errorf("valid checks: %s", got)
	}
	for checks, want := range map[string]string{
		`[{}]`: "checks[0]: give command",
		// what follows from the manifest is not declared: its units, its contracts' /health
		`[{"unit": "docker.service"}]`:                                               `checks[0].unit: unknown key`,
		`[{"http": "http://127.0.0.1:1/"}]`:                                          `checks[0].http: unknown key`,
		`[{"file": "/var/lib/x"}]`:                                                   `checks[0].file: unknown key`,
		`[{"command": ["/usr/bin/true"], "max_age_hours": 1}]`:                       `checks[0].max_age_hours: unknown key`,
		`[{"command": "/usr/bin/true"}]`:                                             "checks[0].command: a list of strings, not a string",
		`[{"command": []}]`:                                                          "checks[0].command is empty",
		`[{"command": ["true"]}]`:                                                    `checks[0].command: the first word "true" must be a plain absolute path`,
		`[{"command": ["/opt/abox/bin/abox", "doctor"]}]`:                            `"/opt/abox/bin/abox" is in abox's tree or state`,
		`[{"command": ["/usr/bin/x", "{{agents.name}}"]}]`:                           "checks[0].command[1]: {{agents.name}} is not a service's placeholder",
		`[{"command": ["/usr/bin/true"], "timeout": 31}]`:                            "checks[0].timeout must be 0-30 seconds",
		`[{"command": ["/usr/bin/true"], "reads": ["/etc/shadow"]}]`:                 `checks[0].reads[0] "/etc/shadow" is not a file of the agents' home`,
		`[{"command": ["/usr/bin/true"], "reads": ["~/a/../../x"]}]`:                 `checks[0].reads[0] "~/a/../../x" is not a file of the agents' home`,
		`[{"command": ["/usr/bin/true"], "reads": ["~/a","~/b","~/c","~/d","~/e"]}]`: "checks[0].reads: 4 files at most",
		// systemd splits a bind list on whitespace and reads a ':' as the bind's options: a host path would follow
		`[{"command": ["/usr/bin/true"], "reads": ["~/.cache/x /run/systemd/private"]}]`: `checks[0].reads[0] "~/.cache/x /run/systemd/private" is not a file of the agents' home`,
		`[{"command": ["/usr/bin/true"], "reads": ["~/a:b"]}]`:                           `checks[0].reads[0] "~/a:b" is not a file of the agents' home`,
		`[{"command": ["/usr/bin/true"], "reads": ["~/a\tb"]}]`:                          `checks[0].reads[0] "~/a\tb" is not a file of the agents' home`,
	} {
		if got := probeProblems(t, checks); !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", checks, got, want)
		}
	}
}

func TestAURLStaysOnTheLoopback(t *testing.T) {
	for _, tc := range []struct {
		port any
		want string // "" when refused
	}{
		{8080, "http://127.0.0.1:8080/health"},
		{"80@example.org", ""},
		{"80@example.org:80", ""},
		{"80.example.org", ""},
	} {
		got, err := ProbeURL("http://127.0.0.1:{{options.port}}/health", map[string]any{"port": tc.port})
		switch {
		case tc.want == "" && err == nil:
			t.Errorf("port %v: %s is accepted", tc.port, got)
		case tc.want != "" && (err != nil || got != tc.want):
			t.Errorf("port %v: %q, %v; want %q", tc.port, got, err, tc.want)
		}
	}
	if _, err := ProbeURL("http://127.0.0.1:{{options.port}}/", nil); err == nil || !strings.Contains(err.Error(), "{{options.port}} has no value") {
		t.Errorf("no value: %v", err)
	}
}
