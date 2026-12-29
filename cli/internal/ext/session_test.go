package ext

import (
	"strings"
	"testing"
)

// The two shapes the release's harnesses take: a server the TUI attaches to (its folder an argument, the cost from
// the server's stats), and a TUI alone (a policy bound read-only, the subscription's key, the cost from a JSON file in
// the home).
func serverSession() *Session {
	return &Session{
		TUI: &SessionTUI{Run: "bin/hx-tui-wrapper", FolderArg: true, Env: []string{"HX_DISABLE_AUTOUPDATE=1"}},
		Server: &SessionServer{Run: "bin/hx-server-wrapper", Binary: "/opt/abox/hx/bin/hx", Reads: []string{"hx.jsonc", "AGENTS.md"},
			Keys: true, Env: []string{"HX_CONFIG_DIR={{config_dir}}/session", "HX_DB={{home}}/.local/share/abox/hx/hx.db"}},
		Prefs: []SessionPref{{Path: ".config/hx/tui.json", Max: 16 << 10, JSON: true}},
		Cost:  &SessionCost{Server: &CostServer{Path: "/api/session/stats?tools=none", User: "hx", At: []string{"data", "cost"}}},
	}
}

func tuiSession() *Session {
	return &Session{
		TUI:  &SessionTUI{Run: "bin/hx-tui-wrapper"},
		Bind: "/etc/hx-code", Key: "anthropic",
		Cost: &SessionCost{HomeJSON: &CostFile{File: ".hx.json", At: []string{"projects", "{folder}", "lastCost"}}},
	}
}

func sessionProblems(m *Manifest, has Payload) string {
	var out []string
	for _, p := range m.Check("hx", has) {
		if strings.Contains(p, "session") {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

func sessionManifest(s *Session) *Manifest {
	return &Manifest{ID: "hx", Origin: OriginAbox, Provides: map[string]Provide{HarnessContract: {Service: "harness",
		EnvPrefixes: []string{"HX_"}, Subscription: &Subscription{Provider: "anthropic"}, Session: s}}}
}

func anyFile(string) bool { return true }

func TestASessionBlockOfEitherShapeIsAccepted(t *testing.T) {
	for name, s := range map[string]*Session{"a server": serverSession(), "a TUI alone": tuiSession()} {
		if got := sessionProblems(sessionManifest(s), anyFile); got != "" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// Each refusal names the field and why.
func TestASessionBlockIsChecked(t *testing.T) {
	for want, change := range map[string]func(s *Session){
		`session.tui.run: "/usr/bin/hx" must be a file in the extension's folder (REL) or its packages' (/opt/abox/hx/...)`: func(s *Session) { s.TUI.Run = "/usr/bin/hx" },
		`session.tui.run: "../hx" must be a file in the extension's folder`:                                                 func(s *Session) { s.TUI.Run = "../hx" },
		`session.server.run: "/opt/abox/other/bin/x" must be a file in the extension's folder`:                              func(s *Session) { s.Server.Run = "/opt/abox/other/bin/x" },
		`session.server.binary: "/usr/bin/hx" must be a file in the extension's packages (/opt/abox/hx/...)`:                func(s *Session) { s.Server.Binary = "/usr/bin/hx" },
		`session.server.reads: "../x" must be a file in the harness's session folder (REL)`:                                 func(s *Session) { s.Server.Reads = []string{"../x"} },
		`session.tui.env: OTHER_X is not under the harness's env_prefixes (HX_)`:                                            func(s *Session) { s.TUI.Env = []string{"OTHER_X=1"} },
		`session.server.env: NO_COLOR is not under the harness's env_prefixes (HX_)`:                                        func(s *Session) { s.Server.Env = []string{"NO_COLOR=1"} },
		`session.server.env: "hx_x=1" is not NAME=VALUE`:                                                                    func(s *Session) { s.Server.Env = []string{"hx_x=1"} },
		`session.server.env: HX_A is given twice`:                                                                           func(s *Session) { s.Server.Env = []string{"HX_A=1", "HX_A=2"} },
		`session.server.env: HX_A's value holds a control character`:                                                        func(s *Session) { s.Server.Env = []string{"HX_A=a\nb"} },
		`session.server.env: HX_A's value holds {{options.x}} (only {{config_dir}} and {{home}})`:                           func(s *Session) { s.Server.Env = []string{"HX_A={{options.x}}"} },
		`session.prefs: "/etc/x.json" must be a file in the person's home (REL)`:                                            func(s *Session) { s.Prefs[0].Path = "/etc/x.json" },
		`session.prefs: "../x.json" must be a file in the person's home (REL)`:                                              func(s *Session) { s.Prefs[0].Path = "../x.json" },
		`session.prefs: .config/hx/tui.json's max 65537 must be 1 to 65536 bytes (64 KiB)`:                                  func(s *Session) { s.Prefs[0].Max = 64<<10 + 1 },
		`session.prefs: .config/hx/tui.json's max 0 must be 1 to 65536 bytes`:                                               func(s *Session) { s.Prefs[0].Max = 0 },
		`session.prefs: ".config/hx/tui.json" is given twice`:                                                               func(s *Session) { s.Prefs = append(s.Prefs, s.Prefs[0]) },
		`session.tui is missing`:                                                  func(s *Session) { s.TUI = nil },
		`session.cost is missing`:                                                 func(s *Session) { s.Cost = nil },
		`session.cost: give one of server`:                                        func(s *Session) { s.Cost.HomeJSON = &CostFile{File: ".x.json", At: []string{"c"}} },
		`session.cost.server: the session has no server (session.server)`:         func(s *Session) { s.Server = nil },
		`session.cost.server.path: "stats" must be the stats' path on the server`: func(s *Session) { s.Cost.Server.Path = "stats" },
		`session.cost.server.user: "Hx" is not a user's name`:                     func(s *Session) { s.Cost.Server.User = "Hx" },
		`session.cost.server.at is empty`:                                         func(s *Session) { s.Cost.Server.At = nil },
		`session.cost.server.at: "a b" is not a key`:                              func(s *Session) { s.Cost.Server.At = []string{"a b"} },
	} {
		s := serverSession()
		change(s)
		if got := sessionProblems(sessionManifest(s), anyFile); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
	for want, change := range map[string]func(s *Session){
		`session.bind: "/etc/abox" must be one folder under /etc (/etc/NAME), outside abox's own`: func(s *Session) { s.Bind = "/etc/abox" },
		`session.bind: "/etc/abox-x" must be one folder under /etc`:                               func(s *Session) { s.Bind = "/etc/abox-x" },
		`session.bind: "/var/lib/hx" must be one folder under /etc`:                               func(s *Session) { s.Bind = "/var/lib/hx" },
		`session.bind: "/etc/hx/policy" must be one folder under /etc`:                            func(s *Session) { s.Bind = "/etc/hx/policy" },
		`session.bind: "/etc/../root" must be one folder under /etc`:                              func(s *Session) { s.Bind = "/etc/../root" },
		`session.key: "openai" must be the subscription's provider`:                               func(s *Session) { s.Key = "openai" },
		`session.cost.home_json.file: "/root/.hx.json" must be a file in the person's home (REL)`: func(s *Session) { s.Cost.HomeJSON.File = "/root/.hx.json" },
		`session.cost.home_json.at: "{home}" is not a key`:                                        func(s *Session) { s.Cost.HomeJSON.At = []string{"{home}"} },
	} {
		s := tuiSession()
		change(s)
		if got := sessionProblems(sessionManifest(s), anyFile); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestASessionsProgramsAreTheExtensionsFiles(t *testing.T) {
	got := sessionProblems(sessionManifest(serverSession()), func(rel string) bool { return rel != "bin/hx-tui-wrapper" })
	if want := "session.tui.run: bin/hx-tui-wrapper is not a file in the extension's folder"; !strings.Contains(got, want) {
		t.Errorf("want %q, got %q", want, got)
	}
	s := tuiSession()
	s.TUI.Run = "/opt/abox/hx/bin/hx"
	if got := sessionProblems(sessionManifest(s), func(string) bool { return false }); got != "" {
		t.Errorf("a packages' program: %s", got)
	}
}

// The key needs the subscription; the block is a trusted harness's only, and agent-harness@1's only.
func TestASessionIsATrustedHarnesssOnly(t *testing.T) {
	m := sessionManifest(tuiSession())
	p := m.Provides[HarnessContract]
	p.Subscription = nil
	m.Provides[HarnessContract] = p
	if got := sessionProblems(m, anyFile); !strings.Contains(got, `session.key: "anthropic" must be the subscription's provider (provides.agent-harness@1.subscription.provider)`) {
		t.Errorf("no subscription: %q", got)
	}
	m = sessionManifest(tuiSession())
	m.Origin = ""
	if got := sessionProblems(m, anyFile); !strings.Contains(got, "provides.agent-harness@1.session: only a trusted extension (one of the release's) declares a session") {
		t.Errorf("an outside extension: %q", got)
	}
	m = &Manifest{ID: "e", Origin: OriginAbox, Provides: map[string]Provide{"trigger@1": {Service: "events", Session: tuiSession()}}}
	if got := strings.Join(m.Check("e", anyFile), "\n"); !strings.Contains(got, "provides.trigger@1: reserved_home, skills_link, subscription, auth, alias, admin and session are a harness's (agent-harness@1) only") {
		t.Errorf("on trigger@1: %q", got)
	}
}

// The block parses from a manifest's JSON with its field names.
func TestASessionBlockParses(t *testing.T) {
	m, err := Parse([]byte(`{"id": "hx", "version": "1.0.0", "name": "Case", "description": "A case.",
  "services": {"harness": {"run": ["/usr/bin/hx"]}},
  "provides": {"agent-harness@1": {"service": "harness", "env_prefixes": ["HX_"],
    "session": {"tui": {"run": "bin/t", "folder_arg": true, "env": ["HX_A=1"]},
      "server": {"run": "bin/s", "binary": "/opt/abox/hx/bin/hx", "reads": ["a.json"], "keys": true, "env": ["HX_B={{home}}/b"]},
      "bind": "/etc/hx", "prefs": [{"path": ".config/hx/tui.json", "max": 16384, "json": true}],
      "cost": {"server": {"path": "/stats?tools=none", "user": "hx", "at": ["data", "cost"]}}}}}}`), "hx")
	if err != nil {
		t.Fatal(err)
	}
	s := m.Provides[HarnessContract].Session
	if s == nil || !s.TUI.FolderArg || s.Server.Binary != "/opt/abox/hx/bin/hx" || !s.Server.Keys || s.Server.Env[0] != "HX_B={{home}}/b" ||
		s.Bind != "/etc/hx" || s.Prefs[0].Max != 16384 || !s.Prefs[0].JSON || s.Cost.Server.At[1] != "cost" {
		t.Errorf("parsed: %+v", s)
	}
}
