package ext

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract"
	"github.com/taseenb/abox/cli/internal/sys"
)

// firstParty: the release's own extensions, as the box loads them.
func firstParty(t *testing.T) Catalog {
	t.Helper()
	cat, problems := Load(sys.OSFS{NoSync: true}, filepath.Join("..", "..", "..", "extensions"), OriginAbox)
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	return cat
}

// renderFirstParty: the system units of the release's extension id, rendered on a box.
func renderFirstParty(t *testing.T, id string) (*Manifest, map[string]string) {
	t.Helper()
	m := firstParty(t)[id]
	p := boxPaths(t, "")
	s := SandboxOf(p, m, SandboxHost{PrivatePIDs: true})
	models := map[string]ResolvedModel{"llm": {API: "openai", Model: "m", Credential: "provider_x"}}
	options, _ := Resolve(m.Options, nil, id)
	units, err := m.RenderAll(RenderInput{Values: Values{Options: options, Home: "/srv/abox-agent", UID: "1001"}, Tree: p.Tree,
		Credstore: p.Credstore, Sandbox: &s, Models: models, Agents: AgentsAccount{User: "abox-agent", Group: "abox-agent",
			AdminHome: "/home/admin", Limits: box.UnitLimits{ServerMemory: "6G", ServerCPU: "300%", ServerTasks: "1024"}}})
	if err != nil {
		t.Fatal(err)
	}
	return m, units
}

// github provides trigger@1 and repo-host@1: a socket unit each (root:abox-NAME 0660, folder 0750) handed to its service
// by name (Sockets=); {{provides.K}} is its own endpoint.
func TestAProvidersSocketsAreSystemds(t *testing.T) {
	m, units := renderFirstParty(t, "github")
	want := map[string]string{"trigger@1": "trigger-1", "repo-host@1": "repo-host-1"}
	for k, slug := range want {
		socket := units["abox-github-"+slug+".socket"]
		for _, line := range []string{"[Socket]", "ListenStream=/run/abox-svc/" + slug + "/github.sock", "SocketUser=root",
			"SocketGroup=abox-" + slug, "SocketMode=0660", "DirectoryMode=0750", "Service=abox-github.service",
			"FileDescriptorName=" + slug, "RemoveOnStop=yes", "WantedBy=sockets.target"} {
			if !slices.Contains(strings.Split(socket, "\n"), line) {
				t.Errorf("%s's socket has no %q:\n%s", k, line, socket)
			}
		}
	}
	service := strings.Split(units["abox-github.service"], "\n")
	for _, line := range []string{"Sockets=abox-github-trigger-1.socket", "Sockets=abox-github-repo-host-1.socket",
		`ExecStart=/opt/abox/node/current/bin/node "` + m.Dir + `/src/server.ts" "/run/github/contracts/trigger-1.sock" "/run/github/contracts/repo-host-1.sock"`} {
		if !slices.Contains(service, line) {
			t.Errorf("the service has no %q:\n%s", line, units["abox-github.service"])
		}
	}
	if got := m.StartedUnits(); !slices.Equal(got, []string{"abox-github-repo-host-1.socket", "abox-github-trigger-1.socket", "abox-github.service"}) {
		t.Errorf("started %q", got)
	}
	if got := m.ServiceUnits(); !slices.Equal(got, []string{"abox-github-repo-host-1.socket", "abox-github-trigger-1.socket", "abox-github.service"}) {
		t.Errorf("units %q", got)
	}
}

// Memory's provider is a oneshot whose endpoint is its URL: no socket unit, proxy, contracts folder,
// {{provides.memory@1}} or ABOX_PROVIDE_MEMORY_1; the URL filled from options.
func TestAURLProviderHasNoSocket(t *testing.T) {
	m, units := renderFirstParty(t, "hindsight")
	if names := slices.Sorted(maps.Keys(units)); !slices.Equal(names, []string{"abox-hindsight.service"}) {
		t.Errorf("rendered %q", names)
	}
	service := units["abox-hindsight.service"]
	if strings.Contains(service, "Sockets=") || strings.Contains(service, "/contracts") {
		t.Errorf("a URL provider is given a socket or a contracts folder:\n%s", service)
	}
	if got := m.StartedUnits(); !slices.Equal(got, []string{"abox-hindsight.service"}) {
		t.Errorf("started %q", got)
	}
	if got := m.ServiceUnits(); !slices.Equal(got, []string{"abox-hindsight.service"}) {
		t.Errorf("units %q", got)
	}
	if got := ProvidesEnv(m, ""); got != nil {
		t.Errorf("the hooks' endpoints %q", got)
	}
	if m.Socketed("memory@1") {
		t.Error("memory@1 is on a socket")
	}
	for _, c := range []struct {
		options map[string]any
		want    string
	}{{map[string]any{"ports": map[string]any{"api": 8888}}, "http://127.0.0.1:8888"},
		{map[string]any{"ports": map[string]any{"api": 18888}}, "http://127.0.0.1:18888"}} {
		if got, err := m.ProvideURL("memory@1", c.options); err != nil || got != c.want {
			t.Errorf("ProvideURL(%v) = %q, %v; want %q", c.options, got, err, c.want)
		}
	}
	// an option's value cannot turn it into another host
	if got, err := m.ProvideURL("memory@1", map[string]any{"ports": map[string]any{"api": "80@example.com"}}); err == nil {
		t.Errorf("ProvideURL with another host = %q", got)
	}
	if got, err := firstParty(t)["github"].ProvideURL("trigger@1", nil); got != "" || err != nil {
		t.Errorf("a socket's contract has a URL: %q %v", got, err)
	}
}

// No rendered unit or core template names a binding or root pre-start in PID 1's mount namespace.
func TestNoUnitNamesABindingOrNsenter(t *testing.T) {
	for _, id := range firstParty(t).IDs() {
		_, units := renderFirstParty(t, id)
		for name, text := range units {
			if strings.Contains(text, "abox-bind") || strings.Contains(text, "nsenter") || strings.Contains(text, "ABOX_BINDINGS") {
				t.Errorf("%s's %s:\n%s", id, name, text)
			}
		}
	}
	templates, err := filepath.Glob(filepath.Join("..", "..", "..", "systemd", "*"))
	if err != nil || len(templates) == 0 {
		t.Fatalf("the templates: %v", err)
	}
	for _, f := range templates {
		data, err := (sys.OSFS{}).ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if text := string(data); strings.Contains(text, "abox-bind") || strings.Contains(text, "nsenter") || strings.Contains(text, "BINDINGS") {
			t.Errorf("%s names a binding", f)
		}
	}
}

// A single contract has one provider on a box; multi (trigger@1) takes all.
func TestASecondProviderOfASingleContractIsRefused(t *testing.T) {
	cat := firstParty(t)
	provider := func(id, k string) *Manifest {
		return &Manifest{ID: id, Services: map[string]Service{"s": {Run: []string{"/usr/bin/s"}}}, Provides: map[string]Provide{k: {Service: "s"}}}
	}
	cat["other-host"], cat["other-events"] = provider("other-host", "repo-host@1"), provider("other-events", "trigger@1")
	lookup := KnownContracts((sys.OSFS{}).ReadFile, registry)
	if got := SingleProblems(cat, []string{"github", "other-events"}, lookup); got != nil {
		t.Errorf("two event sources: %q", got)
	}
	want := "repo-host@1 can have only one provider on a box, but github and other-host provide it. Remove one of them first"
	if got := SingleProblems(cat, []string{"other-host", "github", "docker"}, lookup); !slices.Equal(got, []string{want}) {
		t.Errorf("two repo hosts: %q", got)
	}
}

// Removing github says what the core loses; leaving another provider says nothing.
func TestARemovalSaysWhatTheCoreLoses(t *testing.T) {
	cat := firstParty(t)
	got := CoreLossLines("removing github", cat["github"], cat, []string{"docker"})
	want := []string{"removing github: agentd waits for repo-host@1; no event source remains",
		"removing github: abox doctor and abox repos have no repo host to read (repo-host@1)"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := CoreLossLines("removing hindsight", cat["hindsight"], cat, nil); got != nil {
		t.Errorf("Memory: %q", got)
	}
	cat["other"] = &Manifest{ID: "other", Provides: map[string]Provide{"trigger@1": {Service: "s"}}}
	if got := CoreLossLines("removing github", cat["github"], cat, []string{"other"}); !slices.Equal(got,
		[]string{"removing github: agentd waits for repo-host@1", want[1]}) {
		t.Errorf("another event source stays: %q", got)
	}
}

// SocketService is the service each rendered socket's Service= names (abox-github.service).
func TestSocketServiceIsTheRenderedSocketsService(t *testing.T) {
	seen := 0
	for _, id := range firstParty(t).IDs() {
		m, units := renderFirstParty(t, id)
		for name, text := range units {
			if !strings.HasSuffix(name, ".socket") {
				continue
			}
			_, want, _ := strings.Cut(text, "\nService=")
			want, _, _ = strings.Cut(want, "\n")
			if got, ok := m.SocketService(name); !ok || got != want {
				t.Errorf("%s: SocketService(%s) = %q %v, its Service= %q", id, name, got, ok, want)
			}
			seen++
		}
		if _, ok := m.SocketService(m.ID + ".socket"); ok {
			t.Errorf("%s: a unit that is no provider socket has a service", id)
		}
	}
	if seen < 2 {
		t.Errorf("only %d sockets rendered", seen)
	}
}

// URLContracts, ProviderGroups and ProviderAccounts are the registry's facts (each contract.json's transport, group
// and provider_account), read from the binary's copy: memory@1 alone on a URL, one group per socket contract.
func TestProviderGroupsAndAccountsAreTheRegistrys(t *testing.T) {
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	var urls, groups []string
	accounts := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		c, err := contract.Load(os.ReadFile, registry, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if c.Transport == contract.URL {
			urls = append(urls, e.Name())
		} else {
			groups = append(groups, SvcGroup(e.Name()))
		}
		if c.ProviderAccount != "" {
			accounts[e.Name()] = c.ProviderAccount
		}
	}
	if !slices.Equal(URLContracts, urls) || !slices.Equal(URLContracts, []string{"memory@1"}) {
		t.Errorf("URLContracts %q, the registry's %q", URLContracts, urls)
	}
	if !slices.Equal(ProviderGroups, groups) {
		t.Errorf("ProviderGroups %q, the registry's %q", ProviderGroups, groups)
	}
	if !slices.Contains(ProviderGroups, "abox-agent-harness-1") {
		t.Errorf("ProviderGroups %q has no abox-agent-harness-1", ProviderGroups)
	}
	if !maps.Equal(ProviderAccounts, accounts) || ProviderAccounts["agent-harness@1"] != AsAgents {
		t.Errorf("ProviderAccounts %v, the registry's %v", ProviderAccounts, accounts)
	}
}

// registryFacts reads the lists from the contracts it is given, no name known in advance: a contract added to the
// registry is in them.
func TestRegistryFactsComeFromTheContracts(t *testing.T) {
	file := func(name, facts string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`{"name": "` + name + `", "summary": "a test contract", "binding": "single", ` + facts +
			`, "revision": 1, "operations": {"health": [["GET", "/health"]]}, "risk": {"provide": {"level": "low", "text": "serves it"}}}`)}
	}
	fsys := fstest.MapFS{
		"r/lib/listen.ts":           {Data: []byte("")},
		"r/chat@2/contract.json":    file("chat@2", `"transport": "socket", "group": "abox-chat-2", "provider_account": "agents"`),
		"r/notes@1/contract.json":   file("notes@1", `"transport": "url"`),
		"r/tickets@1/contract.json": file("tickets@1", `"transport": "socket", "group": "abox-tickets-1"`),
		"r/watch@1/contract.json": {Data: []byte(`{"name": "watch@1", "summary": "a core contract", "binding": "single", ` +
			`"provided_by": "core", "transport": "socket", "group": "abox-watch-1", "revision": 1, ` +
			`"operations": {"health": [["GET", "/health"]]}, "risk": {"consume": {"level": "low", "text": "reads it"}}}`)},
	}
	r := registryFacts(fsys, "r")
	if !slices.Equal(r.urls, []string{"notes@1"}) || !slices.Equal(r.groups, []string{"abox-chat-2", "abox-tickets-1", "abox-watch-1"}) ||
		!maps.Equal(r.accounts, map[string]string{"chat@2": AsAgents}) || !slices.Equal(r.core, []string{"watch@1"}) {
		t.Errorf("registry %+v", r)
	}
	if !slices.Equal(CoreContracts, []string{"run-state@1"}) {
		t.Errorf("CoreContracts %q", CoreContracts)
	}
}

// The opencode extension is no single contract's second provider; agent-harness@1 is multi, so two harnesses are no
// single problem (the configuration's validation allows a second one beside the default, isolated).
func TestTheOpenCodeExtensionIsAddable(t *testing.T) {
	cat := firstParty(t)
	lookup := KnownContracts((sys.OSFS{}).ReadFile, registry)
	if got := SingleProblems(cat, []string{"docker", "opencode"}, lookup); got != nil {
		t.Errorf("%q", got)
	}
	if got := SingleProblems(cat, []string{"claude-code", "opencode"}, lookup); got != nil {
		t.Errorf("two harnesses: %q", got)
	}
}

// The placeholder pattern takes {{provides.K}} only: {{uses.K}} is the text it is.
func TestThePlaceholderPatternTakesNoUses(t *testing.T) {
	if !placeholderRe.MatchString("{{provides.memory@1}}") {
		t.Fatal("{{provides.memory@1}} is not a placeholder")
	}
	if placeholderRe.MatchString("{{uses.memory@1}}") {
		t.Fatal("{{uses.memory@1}} is still a placeholder")
	}
}
