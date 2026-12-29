package ext

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// Two extensions, four services: an own one with $ and % in its variables, consuming run-state@1; a oneshot
// that stays active; an agents' notify one (svc-case); a root Docker one with a credential and timeout, and a root
// oneshot like Memory's compose up (svc-dock, its Compose project in each unit).
const (
	renderCase = `{"id": "svc-case", "version": "1.0.0", "name": "Case", "description": "A case.",
  "options": {"port": {"type": "number", "format": "port", "default": 18080, "description": "A port."},
    "word": {"type": "string", "default": "hi", "description": "A word."}},
  "data": {"dirs": ["/var/lib/svc-case"]},
  "consumes": {"run-state@1": {"service": "svc-case"}},
  "services": {
    "svc-case": {"run": ["{{ext.dir}}/bin/serve", "--port", "{{options.port}}", "--word={{options.word}}"],
      "stop": ["{{ext.dir}}/bin/serve", "--stop"],
      "env": {"PRICE": "5$ at 100% \"off\"", "WORD": "{{options.word}}", "HOME_DIR": "{{agents.home}}",
        "ADDR": "127.0.0.1:{{options.port}}"}},
    "sweep": {"run": ["{{node}}", "{{ext.dir}}/hooks/sweep.ts", "%h"], "type": "oneshot"},
    "watch": {"run": ["/usr/bin/dockerd-rootless.sh"], "as": "agents", "type": "notify", "delegate": true, "restart": "always",
      "env": {"XDG_RUNTIME_DIR": "/run/user/{{agents.uid}}"}}}}`
	renderDock = `{"id": "svc-dock", "version": "1.0.0", "name": "Dock", "description": "A case.",
  "capabilities": {"docker": {"images": {"app": "ghcr.io/o/app:1.0.0@sha256:c29f30688a9ad961691bdf0ec1650717cc132a5814619d80f80463d6e4c42e47"}}},
  "credentials": {"svc_dock_token": {"generate": "hex32"}},
  "data": {"dirs": ["/var/lib/svc-dock"]},
  "services": {
    "worker": {"run": ["/usr/bin/docker", "compose", "run", "app"], "as": "root",
      "env": {"APP_IMAGE": "{{images.app}}"},
      "stop": ["/usr/bin/docker", "compose", "down"], "network": true,
      "credentials": ["svc_dock_token"], "timeout": 120},
    "up": {"run": ["{{node}}", "{{ext.dir}}/bin/up.ts", "up"], "stop": ["{{node}}", "{{ext.dir}}/bin/up.ts", "stop"], "as": "root",
      "type": "oneshot", "timeout": 900, "credentials": ["svc_dock_token"]}}}`
	renderCompose = "services:\n  app:\n    image: ${ABOX_IMAGE_APP:?}\n    volumes:\n      - /var/lib/svc-dock/db:/db\n" + ComposeNetworks
	// a service on two models of two providers: keys loaded, placeholders filled, a missing base URL or reasoning as ""
	renderModel = `{"id": "svc-model", "version": "1.0.0", "name": "Model", "description": "A case.",
  "options": {"llm": {"type": "object", "description": "Its model.", "required": ["provider", "model"],
    "properties": {"provider": {"type": "string", "format": "provider-id", "description": "A provider."},
      "model": {"type": "string", "description": "A model."}}}},
  "models": {"llm": {"option": "llm", "apis": ["openai"]}, "fast": {"option": "llm", "apis": ["anthropic"]}},
  "services": {
    "ask": {"run": ["/usr/bin/ask", "--model={{models.llm.model}}", "--key={{models.llm.credential}}"], "models": ["llm", "fast"],
      "env": {"LLM_API": "{{models.llm.api}}", "LLM_PROVIDER": "{{models.llm.provider}}", "LLM_BASE_URL": "{{models.llm.base_url}}", "LLM_REASONING": "{{models.llm.reasoning}}",
        "FAST_API": "{{models.fast.api}}", "FAST_MODEL": "{{models.fast.model}}", "FAST_BASE_URL": "{{models.fast.base_url}}",
        "FAST_REASONING": "{{models.fast.reasoning}}", "FAST_KEY": "{{models.fast.credential}}"}}}}`
)

var renderModels = map[string]ResolvedModel{
	"llm":  {API: "openai", Provider: "mine", Model: "m-1", BaseURL: "https://m.test/v1", Reasoning: "none", Credential: "provider_mine"},
	"fast": {API: "anthropic", Provider: "anthropic", Model: "claude-haiku-5-5", Credential: "provider_anthropic"},
}

// renderManifest: data's manifest, checked, in an outside tree; with compose, its compose.yaml.
func renderManifest(t *testing.T, data string, compose ...string) (*Manifest, RenderInput) {
	t.Helper()
	m, err := Parse([]byte(data), "case")
	if err != nil {
		t.Fatal(err)
	}
	m.Origin = OriginOutside
	p := boxPaths(t, "")
	m.Dir = box.OutsideCatalog(p) + "/" + m.ID + "/" + OutsideTree
	if len(compose) > 0 {
		m.applyCompose(FilesReader(m.Dir, map[string][]byte{ComposeFile: []byte(compose[0])}))
		if problems := m.checkCompose(); problems != nil {
			t.Fatal(strings.Join(problems, "\n"))
		}
	}
	if problems := m.Check(m.ID, func(string) bool { return true }); problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	s := SandboxOf(p, m, SandboxHost{PrivatePIDs: true, Homes: []string{"/srv/abox", "/srv/abox-agent"}})
	return m, RenderInput{Values: Values{Options: map[string]any{"port": 18080.0, "word": `a b\c"d$e%f`}, Home: "/srv/abox-agent", UID: "1001"},
		Tree: p.Tree, Credstore: p.Credstore, Sandbox: &s}
}

func TestTheUnitsAreRendered(t *testing.T) {
	dir := filepath.Join("testdata", "render")
	update := os.Getenv("ABOX_GOLDEN_UPDATE") == "1" || clitest.Updating()
	got := map[string]string{}
	for _, c := range []struct {
		data, compose string
		started       []string
	}{
		{renderCase, "", []string{"abox-svc-case-sweep.service", "abox-svc-case.service"}},
		{renderDock, renderCompose, []string{"abox-svc-dock-up.service", "abox-svc-dock-worker.service", "abox-svc-dock.service"}},
		{renderModel, "", []string{"abox-svc-model-ask.service"}},
	} {
		var compose []string
		if c.compose != "" {
			compose = []string{c.compose}
		}
		m, in := renderManifest(t, c.data, compose...)
		in.Models = renderModels
		system, err := m.RenderAll(in)
		if err != nil {
			t.Fatal(err)
		}
		agents, err := m.RenderAgents(in)
		if err != nil {
			t.Fatal(err)
		}
		if names := slices.Sorted(maps.Keys(system)); !slices.Equal(names, m.ServiceUnits()) {
			t.Errorf("%s: rendered %q, ServiceUnits %q", m.ID, names, m.ServiceUnits())
		}
		if names := slices.Sorted(maps.Keys(agents)); !slices.Equal(names, m.AgentsServiceUnits()) {
			t.Errorf("%s: rendered %q, AgentsServiceUnits %q", m.ID, names, m.AgentsServiceUnits())
		}
		if started := m.StartedUnits(); !slices.Equal(started, c.started) {
			t.Errorf("%s: StartedUnits %q", m.ID, started)
		}
		if again, _ := m.RenderAll(in); !maps.Equal(again, system) {
			t.Errorf("%s: two renders differ", m.ID)
		}
		maps.Copy(got, system)
		maps.Copy(got, agents)
	}
	// the Compose project: in each unit of a Compose extension only
	for name, text := range got {
		if has := strings.Contains(text, "\n"+`Environment="COMPOSE_PROJECT_NAME=abox-svc-dock"`+"\n"); has != strings.Contains(name, "svc-dock") {
			t.Errorf("%s: the Compose project %v:\n%s", name, has, text)
		}
	}
	// a oneshot: active once up exits, never restarted by systemd
	if up := got["abox-svc-dock-up.service"]; !strings.Contains(up, "\nType=oneshot\nRemainAfterExit=yes\n") || strings.Contains(up, "\nRestart=") {
		t.Errorf("a oneshot service:\n%s", up)
	}
	for name, text := range got {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if want, err := os.ReadFile(path); err != nil || string(want) != text {
			t.Errorf("%s differs from its golden file (ABOX_GOLDEN_UPDATE=1 writes it)\n--- got ---\n%s\n--- want ---\n%s", name, text, want)
		}
		if strings.Contains(text, "\r") || !strings.HasSuffix(text, "\n") || strings.Contains(text, "\n\n\n") {
			t.Errorf("%s: not LF lines with one blank line between sections and a trailing newline", name)
		}
	}
	for _, sub := range []string{"", "lan"} {
		entries, _ := os.ReadDir(filepath.Join(dir, sub))
		for _, e := range entries {
			name := filepath.ToSlash(filepath.Join(sub, e.Name()))
			if _, ok := got[name]; !ok && !update && !(e.IsDir() && name == "lan") {
				t.Errorf("%s: a golden file no service renders", name)
			}
		}
	}
}

// Docker access binds the daemon's socket into hooks and services alike; without it the hooks' profile is unchanged
// (TestTheHookSandboxIsPinned).
func TestDockerAccessBindsTheSocket(t *testing.T) {
	m, s := helloSandbox(t, "")
	before := SandboxProfile(m, s)
	if slices.ContainsFunc(before, func(p string) bool { return strings.Contains(p, "docker.sock") }) {
		t.Errorf("no Docker access, yet the socket: %q", before)
	}
	s.Docker = true
	if got := prop(SandboxProfile(m, s), "BindPaths"); got != "-/run/hello /var/lib/hello /var/backups/hello/db -/run/docker.sock" {
		t.Errorf("a hook with Docker access: BindPaths=%s", got)
	}
	dock, in := renderManifest(t, renderDock, renderCompose)
	if !in.Sandbox.Docker {
		t.Error("SandboxOf: no Docker for capabilities.docker")
	}
	units, err := RenderUnits(dock, "worker", in)
	if err != nil {
		t.Fatal(err)
	}
	if text := units["abox-svc-dock-worker.service"]; !strings.Contains(text, "\nBindPaths=-/run/svc-dock -/var/lib/svc-dock -/run/docker.sock\n") {
		t.Errorf("a service with Docker access:\n%s", text)
	}
}

func TestARenderRefusesWhatItCannotFill(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Manifest, *RenderInput)
		want string
	}{
		{"svc-case", func(_ *Manifest, in *RenderInput) { in.Values.Home = "" }, "services.svc-case.env.HOME_DIR: {{agents.home}} has no value"},
		{"svc-case", func(m *Manifest, _ *RenderInput) { m.Dir = "/var/lib/my ext" }, `services.svc-case.run[0]: "/var/lib/my ext/bin/serve", filled, is not a plain absolute path`},
		{"svc-case", func(_ *Manifest, in *RenderInput) { in.Values.Options["word"] = "a\nb" }, `services.svc-case.run[3]: "--word=a\nb", filled, holds the control character U+000A`},
	} {
		m, in := renderManifest(t, renderCase)
		c.edit(m, &in)
		if _, err := RenderUnits(m, c.name, in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %s", c.want, err, c.want)
		}
	}
	for _, c := range []struct {
		edit func(*Manifest, *RenderInput)
		want string
	}{
		{func(_ *Manifest, in *RenderInput) { in.Models = map[string]ResolvedModel{"llm": renderModels["llm"]} }, "svc-model: services.ask.models: model fast is not resolved"},
		{func(m *Manifest, _ *RenderInput) {
			s := m.Services["ask"]
			s.Models = []string{"llm"}
			m.Services["ask"] = s
		}, "services.ask.env.FAST_API: {{models.fast.api}} has no value"},
	} {
		m, in := renderManifest(t, renderModel)
		in.Models = renderModels
		c.edit(m, &in)
		if _, err := RenderUnits(m, "ask", in); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %s", c.want, err, c.want)
		}
	}
}

// A supplied credential loads only once sealed (systemd refuses a missing file), so sealing changes the unit's text and
// restarts it; an own service reads credentials as a root one does, and its /run/ID is 0700.
func TestASuppliedCredentialIsLoadedOnceSealed(t *testing.T) {
	m, in := renderManifest(t, `{"id": "svc-own", "version": "1.0.0", "name": "Own", "description": "A case.",
  "credentials": {"svc_own_token": {"supplied": true}, "svc_own_key": {"supplied": true}, "svc_own_salt": {"generate": "hex32"}},
  "services": {"svc-own": {"run": ["/usr/bin/serve"], "network": true, "credentials": ["svc_own_token", "svc_own_key"]},
    "salt": {"run": ["/usr/bin/salt"], "credentials": ["svc_own_salt", "svc_own_token"]}}}`)
	render := func(sealed ...string) map[string]string {
		t.Helper()
		in.Sealed = func(name string) bool { return slices.Contains(sealed, name) }
		units, err := m.RenderAll(in)
		if err != nil {
			t.Fatal(err)
		}
		return units
	}
	loads := func(text string) []string {
		var out []string
		for _, line := range strings.Split(text, "\n") {
			if v, ok := strings.CutPrefix(line, "LoadCredentialEncrypted="); ok {
				name, _, _ := strings.Cut(v, ":")
				out = append(out, name)
			}
		}
		return out
	}
	const unit, salt = "abox-svc-own.service", "abox-svc-own-salt.service"
	none, one, both := render(), render("svc_own_key"), render("svc_own_token", "svc_own_key", "svc_own_salt")
	for _, c := range []struct {
		units map[string]string
		name  string
		want  []string
	}{
		{none, unit, nil},
		{none, salt, []string{"svc_own_salt"}}, // a generated one is sealed by the converge, before its units start
		{one, unit, []string{"svc_own_key"}},
		{both, unit, []string{"svc_own_token", "svc_own_key"}},
		{both, salt, []string{"svc_own_salt", "svc_own_token"}},
	} {
		if got := loads(c.units[c.name]); !slices.Equal(got, c.want) {
			t.Errorf("%s loads %q, want %q", c.name, got, c.want)
		}
	}
	if none[unit] == one[unit] || one[unit] == both[unit] {
		t.Error("sealing a supplied credential leaves the unit's text as it was: its service would not restart")
	}
	in.Sealed = nil
	if again, _ := m.RenderAll(in); again[unit] != none[unit] {
		t.Error("no Sealed is not none sealed")
	}
	creds := "-/run/credentials/" + unit
	for _, c := range []struct {
		text string
		bind bool
	}{{none[unit], false}, {one[unit], true}, {both[unit], true}} {
		if got := strings.Contains(prop(strings.Split(c.text, "\n"), "BindReadOnlyPaths"), creds); got != c.bind {
			t.Errorf("the credentials' folder bound: %v, want %v:\n%s", got, c.bind, c.text)
		}
	}
	for _, line := range []string{"DynamicUser=yes", "User=svc-own", "RuntimeDirectory=svc-own", "RuntimeDirectoryMode=0700",
		"RuntimeDirectoryPreserve=yes"} {
		if !strings.Contains(both[unit], "\n"+line+"\n") {
			t.Errorf("an own service has no %s:\n%s", line, both[unit])
		}
	}
}
