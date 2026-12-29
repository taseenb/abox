package ext

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// The unit files abox writes from a manifest's services: a system service's .service (its sandbox in its own text), a
// provided contract's socket, an agents' user service (no sandbox: the agents' own powers). Every value an extension or
// option gives is quoted for systemd, so no prefix, specifier or variable expansion reaches it, and a command's first
// word is a plain absolute path.

// RenderInput: what a service's units are filled with besides the manifest.
type RenderInput struct {
	// Values: the options, the agents' home and uid.
	Values Values
	// Tree: the release tree, for {{node}}.
	Tree      string
	Credstore string
	// Sandbox: a system service's sandbox; an agents' service has none.
	Sandbox *Sandbox
	// Models: the extension's resolved models, by name.
	Models map[string]ResolvedModel
	// Root: the box's root ("" on a box), prefixing /run paths.
	Root string
	// Agents: the account an agents' provider's system unit runs as.
	Agents AgentsAccount
	// HarnessKeys: the sealed provider_<id> keys an agents' provider (the harness) loads, one per provider the
	// configuration names.
	HarnessKeys []string
	// Sealed: whether a credential is sealed (nil: none). A supplied credential is loaded only once sealed: systemd
	// refuses a unit whose LoadCredentialEncrypted= file is missing. Sealing changes the unit's text, which restarts
	// it.
	Sealed func(name string) bool
}

const (
	unitStartLimitInterval = 300
	unitStartLimitBurst    = 5
	unitRestartSec         = 2
)

// systemd unquotes and C-unescapes a quoted word, then expands specifiers (%), and an Exec word's variables ($) at run;
// Environment= expands specifiers only.
var (
	execEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`, `%`, `%%`)
	envEscaper  = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
)

// StartedUnits: the system units abox enables and starts, sorted, but a service that starts on use, which its socket
// starts (StartsOnUse: listed for its inputs). All agents' services are started too.
func (m *Manifest) StartedUnits() []string {
	var out []string
	for name := range m.Services {
		if !m.userService(name) {
			out = append(out, m.UnitBase(name)+".service")
		}
	}
	out = append(out, m.SocketUnits()...)
	slices.Sort(out)
	return out
}

// RenderAll: the unit files of every system service, by file name.
func (m *Manifest) RenderAll(in RenderInput) (map[string]string, error) {
	return m.renderEach(in, func(name string) bool { return !m.userService(name) })
}

// RenderAgents: the unit files of every agents' service, by file name.
func (m *Manifest) RenderAgents(in RenderInput) (map[string]string, error) {
	return m.renderEach(in, m.userService)
}

func (m *Manifest) renderEach(in RenderInput, pick func(string) bool) (map[string]string, error) {
	out := map[string]string{}
	for _, name := range m.ServiceNames() {
		if !pick(name) {
			continue
		}
		units, err := RenderUnits(m, name, in)
		if err != nil {
			return nil, err
		}
		for u, text := range units {
			out[u] = text
		}
	}
	return out, nil
}

// RenderUnits: the unit files of service name, by file name. It fails on the first value it cannot fill or that systemd
// would read otherwise: a missing placeholder, a control character, a first word that is not a plain absolute path.
func RenderUnits(m *Manifest, name string, in RenderInput) (map[string]string, error) {
	s, ok := m.Services[name]
	if !ok {
		return nil, fmt.Errorf("%s: no service %q", m.ID, name)
	}
	r := renderer{m: m, name: name, s: s, in: in, at: m.ID + ": services." + name}
	return r.units()
}

type renderer struct {
	m    *Manifest
	name string
	s    Service
	in   RenderInput
	at   string
	// models: fills {{models.NAME.FIELD}} (run and env only)
	models bool
}

func (r renderer) withModels() renderer {
	r.models = true
	return r
}

func (r renderer) modelCredentials() ([]string, error) {
	var out []string
	for _, name := range r.s.Models {
		model, ok := r.in.Models[name]
		if !ok || model.Credential == "" {
			return nil, fmt.Errorf("%s.models: model %s is not resolved", r.at, name)
		}
		out = Add(out, model.Credential)
	}
	return out, nil
}

func (r renderer) ownCredentials() []string {
	var out []string
	for _, c := range r.s.Credentials {
		if r.m.Credentials[c].Supplied && (r.in.Sealed == nil || !r.in.Sealed(c)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (r renderer) agents() bool { return r.m.userService(r.name) }

// agentsProvider: a system unit run by the agents' account, with no abox sandbox (the agents' own powers).
func (r renderer) agentsProvider() bool { return r.m.agentsProvider(r.name) }

func (m *Manifest) hasOwnService() bool {
	for _, s := range m.Services {
		if s.Account() == AsOwn {
			return true
		}
	}
	return false
}

// StateDir: /var/lib/ID when data.dirs holds it and a service runs on the own account: that service's StateDirectory=ID
// (0700), kept by systemd at /var/lib/private/ID with /var/lib/ID a link (roots reach it through the link). ""
// otherwise.
func (m *Manifest) StateDir() string {
	dir := "/var/lib/" + m.ID
	if m.Data == nil || !slices.Contains(m.Data.Dirs, dir) || !m.hasOwnService() {
		return ""
	}
	return dir
}

func PrivateStateDir(id string) string { return "/var/lib/private/" + id }

func (r renderer) provided() []string {
	if r.agents() {
		return nil
	}
	var out []string
	for _, k := range r.m.ProvidedBy(r.name) {
		if r.m.Socketed(k) {
			out = append(out, k)
		}
	}
	return out
}

func (r renderer) base() string {
	if r.agents() {
		return r.m.agentsUnitBase(r.name)
	}
	return r.m.UnitBase(r.name)
}

func (r renderer) docker() bool {
	return !r.agents() && r.m.Capabilities != nil && r.m.Capabilities.Docker != nil
}

func (r renderer) units() (map[string]string, error) {
	if a := r.in.Agents; r.agentsProvider() && (a.User == "" || a.AdminHome == "" || a.Limits.ServerMemory == "" ||
		a.Limits.ServerTasks == "" || a.Limits.ServerCPU == "") {
		return nil, fmt.Errorf("%s: an agents' provider needs the agents' account, the admin's home and the box's limits", r.at)
	}
	if !r.agents() && !r.agentsProvider() && r.in.Sandbox == nil {
		return nil, fmt.Errorf("%s: a system service needs its sandbox", r.at)
	}
	unit := r.base() + ".service"
	service, err := r.service(unit)
	if err != nil {
		return nil, err
	}
	out := map[string]string{unit: service}
	maps.Copy(out, r.renderProvided(r.provided()))
	return out, nil
}

func (r renderer) header() string {
	return "# Written by abox from extension " + r.m.ID + "'s manifest (services." + r.name + "): edit the manifest."
}

func (r renderer) description() string { return "Description=" + r.m.ID + ": " + r.name }

func (r renderer) service(unit string) (string, error) {
	// own credentials, then the models' provider keys (provider_<id>): $CREDENTIALS_DIRECTORY/NAME
	keys, err := r.modelCredentials()
	if err != nil {
		return "", err
	}
	loaded := append(r.ownCredentials(), keys...)
	if r.agentsProvider() {
		for _, k := range r.in.HarnessKeys {
			loaded = Add(loaded, k)
		}
	}
	var after, wants []string
	if r.s.Network || r.agentsProvider() {
		after, wants = Add(after, "network-online.target"), Add(wants, "network-online.target")
	}
	if r.docker() {
		after = Add(after, "docker.service")
	}
	if r.agents() && r.s.Delegate {
		after, wants = Add(after, "dbus.socket"), Add(wants, "dbus.socket")
	}
	head := []string{r.description()}
	if len(after) > 0 {
		head = append(head, "After="+strings.Join(after, " "))
	}
	if len(wants) > 0 {
		head = append(head, "Wants="+strings.Join(wants, " "))
	}
	if r.docker() {
		head = append(head, "Requires=docker.service")
	}
	head = append(head, r.startLimit()...)

	kind := r.s.Kind()
	body := []string{"Type=" + kind}
	if kind == ServiceNotify {
		body = append(body, "NotifyAccess=all")
	}
	if kind == ServiceOneshot {
		body = append(body, "RemainAfterExit=yes")
	}
	run := r.s.Run
	if run == nil {
		run = r.m.implied(KindService, r.name)
	}
	start, err := r.withModels().command("run", run)
	if err != nil {
		return "", err
	}
	provided := r.provided()
	if len(provided) > 0 {
		// the endpoints' folder, made each start (RuntimeDirectoryPreserve=yes keeps /run/ID): where the service
		// listens with no socket handed; /run/ID keeps everyone else out
		body = append(body, "ExecStartPre="+mkdirBin+` "-p" "-m" "0755" "`+execEscaper.Replace(r.in.Root+ContractsDir(r.m.ID))+`"`)
	}
	body = append(body, "ExecStart="+start)
	if r.s.Stop != nil {
		stop, err := r.command("stop", r.s.Stop)
		if err != nil {
			return "", err
		}
		body = append(body, "ExecStop="+stop)
	}
	if restart := r.restart(); restart != RestartNo {
		body = append(body, "Restart="+restart, "RestartSec="+strconv.Itoa(r.restartSec()))
	}
	body = append(body, r.stopTimeout()...)
	if r.s.Timeout > 0 {
		body = append(body, "TimeoutStartSec="+strconv.Itoa(int(r.s.Timeout)))
	}
	for _, k := range provided {
		body = append(body, "Sockets="+SocketUnit(r.m.ID, k))
	}
	body = append(body, "KillMode=mixed", "SyslogIdentifier="+r.base(), SandboxUMask)
	for _, k := range sortedKeys(r.s.Env) {
		v, err := r.withModels().fill("env."+k, r.s.Env[k])
		if err != nil {
			return "", err
		}
		body = append(body, `Environment="`+envEscaper.Replace(k+"="+v)+`"`)
	}
	if r.s.Run == nil {
		// the runner's service reads its options (ctx.options) as a hook and a check do: a change restarts it
		opts, err := json.Marshal(r.in.Values.Options)
		if err != nil {
			return "", err
		}
		body = append(body, `Environment="`+envEscaper.Replace(OptionsEnv+"="+string(opts))+`"`)
	}
	if project := r.m.ComposeProject(); project != "" {
		// what its removal takes down: the project Compose names containers after (no -p), its bridge, its file (no -f), the CLI
		// folder in private /tmp, each image
		compose := []string{ComposeProjectEnv + "=" + project, BridgeEnv + "=" + r.m.ComposeBridge()}
		if file := r.m.ComposePath(); file != "" {
			compose = append(compose, ComposeFileEnv+"="+file)
		}
		compose = append(compose, DockerConfigEnv+"="+ComposeDockerConfig)
		images := r.m.Images()
		for _, name := range sortedKeys(images) {
			compose = append(compose, ImageEnv(name)+"="+images[name])
		}
		for _, kv := range compose {
			body = append(body, `Environment="`+envEscaper.Replace(kv)+`"`)
		}
	}
	for _, k := range provided {
		body = append(body, `Environment="`+envEscaper.Replace(ProvideEnv(k)+"="+r.in.Root+Endpoint(r.m.ID, k))+`"`)
	}
	body = append(body, r.consumedEnv()...)
	if r.s.Account() == AsRoot && len(provided) > 0 && !r.m.hasOwnService() {
		// a root provider's /run/ID (root's 0700) kept across stops, so a proxy's bind of its contracts folder survives
		// restarts; an own service's RuntimeDirectory= already makes it
		body = append(body, "RuntimeDirectory="+r.m.ID, "RuntimeDirectoryMode=0700", "RuntimeDirectoryPreserve=yes")
	}
	if r.agentsProvider() {
		body = append(body, r.providerAccount()...)
	}
	if r.s.Account() == AsOwn {
		// the services share one dynamic account named after the id, never the manifest's choice; its /run/ID is 0700
		body = append(body, "DynamicUser=yes", "User="+r.m.ID, "RuntimeDirectory="+r.m.ID, "RuntimeDirectoryMode=0700",
			"RuntimeDirectoryPreserve=yes")
		if r.m.StateDir() != "" {
			// its /var/lib/ID: systemd moves it to /var/lib/private/ID at first start and chowns it each start
			body = append(body, "StateDirectory="+r.m.ID, "StateDirectoryMode=0700")
		}
		groups := r.consumedGroups()
		if r.docker() {
			groups = append([]string{"docker"}, groups...)
		}
		if len(groups) > 0 {
			body = append(body, "SupplementaryGroups="+strings.Join(groups, " "))
		}
	}
	for _, c := range loaded {
		body = append(body, "LoadCredentialEncrypted="+c+":"+path.Join(r.in.Credstore, box.CredentialFile(c)))
	}
	if r.agents() && r.s.Delegate {
		body = append(body, "Delegate=yes")
	}
	if r.agentsProvider() {
		body = append(body, r.in.Agents.sandbox(r.in.Values.Home, r.servedPort(), unit)...)
	}
	if !r.agents() && !r.agentsProvider() {
		body = append(body, r.m.serviceBounds()...)
		// a loaded key binds the credentials' folder into the read-only /run
		body = append(body, r.sandbox().lines(r.m, unit, r.s.Network, len(loaded) > 0, r.s.Account() == AsOwn)...)
	}

	sections := [][]string{{r.header(), "[Unit]"}, append([]string{"[Service]"}, body...)}
	sections[0] = append(sections[0], head...)
	switch {
	case r.agents():
		sections = append(sections, []string{"[Install]", "WantedBy=default.target"})
	case r.m.StartsOnUse(r.name):
		// no [Install]: its socket starts it on first use, and nothing enables it (onuse.go)
	default:
		sections = append(sections, []string{"[Install]", "WantedBy=multi-user.target"})
	}
	return joinSections(sections), nil
}

func (r renderer) restart() string {
	switch {
	case r.s.Restart != "":
		return r.s.Restart
	case r.s.Kind() == ServiceOneshot:
		return RestartNo
	}
	return RestartOnFailure
}

func (r renderer) command(key string, argv []string) (string, error) {
	words, err := r.argv(key, argv)
	if err != nil {
		return "", err
	}
	for i := 1; i < len(words); i++ {
		words[i] = `"` + execEscaper.Replace(words[i]) + `"`
	}
	return strings.Join(words, " "), nil
}

// argv: a command's words filled; the first must be a plain absolute path.
func (r renderer) argv(key string, argv []string) ([]string, error) {
	words := make([]string, len(argv))
	for i, w := range argv {
		filled, err := r.fill(fmt.Sprintf("%s[%d]", key, i), w)
		if err != nil {
			return nil, err
		}
		if i == 0 && (!commandPathPattern.MatchString(filled) || path.Clean(filled) != filled) {
			return nil, fmt.Errorf("%s.%s[0]: %q, filled, is not a plain absolute path (letters, digits, '.', '_', '-' and '/')", r.at, key, filled)
		}
		words[i] = filled
	}
	return words, nil
}

// CheckArgv: m's n-th command check's words, filled as a service's; the first a plain absolute path. Whoever runs them
// keeps systemd's expansion off them.
func (m *Manifest) CheckArgv(n int, in RenderInput) ([]string, error) {
	r, c := renderer{m: m, in: in, at: fmt.Sprintf("%s: checks[%d]", m.ID, n)}, m.Checks[n]
	if c.Command == nil {
		return r.argv("command", m.implied(KindCheck, c.Name))
	}
	return r.argv("command", c.Command)
}

// fill: a word's placeholders, each replaced once (a value is not read again).
func (r renderer) fill(at, text string) (string, error) {
	var bad error
	out := placeholderRe.ReplaceAllStringFunc(text, func(found string) string {
		name := strings.TrimSpace(found[2 : len(found)-2])
		switch {
		case name == "ext.dir" && r.m.Dir != "":
			return r.m.Dir
		case name == "node" && r.in.Tree != "":
			return NodeBin(r.in.Tree)
		case name == runnerPlaceholder && r.in.Tree != "":
			return RunnerScript(r.in.Tree)
		case strings.HasPrefix(name, "images."):
			if ref, ok := r.m.Images()[strings.TrimPrefix(name, "images.")]; ok {
				return ref
			}
		case strings.HasPrefix(name, "models."):
			// a missing base URL or reasoning fills as ""
			model, field, _ := strings.Cut(strings.TrimPrefix(name, "models."), ".")
			if resolved, ok := r.in.Models[model]; ok && r.models && slices.Contains(r.s.Models, model) {
				if v, ok := resolved.Field(field); ok {
					return v
				}
			}
		case strings.HasPrefix(name, "provides."):
			// a socket contract's endpoint (none for an agents' service)
			if k := strings.TrimPrefix(name, "provides."); !r.agents() && r.m.Socketed(k) {
				return r.in.Root + Endpoint(r.m.ID, k)
			}
		case name != "ext.dir" && name != "node" && name != runnerPlaceholder:
			if v, err := Fill(found, r.in.Values); err == nil {
				return v
			}
		}
		if bad == nil {
			bad = fmt.Errorf("{{%s}} has no value", name)
		}
		return found
	})
	if bad != nil {
		return "", fmt.Errorf("%s.%s: %w", r.at, at, bad)
	}
	if i := strings.IndexFunc(out, isControl); i >= 0 {
		return "", fmt.Errorf("%s.%s: %q, filled, holds the control character %U", r.at, at, out, []rune(out[i:])[0])
	}
	return out, nil
}

func joinSections(sections [][]string) string {
	parts := make([]string, len(sections))
	for i, s := range sections {
		parts[i] = strings.Join(s, "\n") + "\n"
	}
	return strings.Join(parts, "\n")
}
