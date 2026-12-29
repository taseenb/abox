package ext

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The services an extension declares: abox writes their units, with the sandbox in a system service's own text, so no
// extension unit text reaches systemd. System units: abox-ID.service or abox-ID-NAME.service (plus a .socket per
// provided contract); agents' user units: ID.service or ID-NAME.service.

// Service is one declared service.
type Service struct {
	Run         []string          `json:"run,omitempty"`
	Stop        []string          `json:"stop,omitempty"`
	Type        string            `json:"type,omitempty"`
	As          string            `json:"as,omitempty"`
	Restart     string            `json:"restart,omitempty"`
	Network     bool              `json:"network,omitempty"`
	Delegate    bool              `json:"delegate,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Credentials []string          `json:"credentials,omitempty"`
	// Models: the models the service runs on; it loads their provider keys, and run and env take {{models.NAME.FIELD}}.
	Models  []string `json:"models,omitempty"`
	Timeout Seconds  `json:"timeout,omitempty"`
}

// Capabilities: what an extension reaches beyond its own namespace, each counted in its Risk.
type Capabilities struct {
	Docker *DockerAccess `json:"docker,omitempty"`
}

// DockerAccess: hooks and services drive the root Docker daemon (a Compose file implies it); Images by name, each
// pinned REPO:TAG@sha256:HEX.
type DockerAccess struct {
	Images map[string]string `json:"images,omitempty"`
}

var (
	// {{images.NAME}}'s name (letters and _ only)
	imageNamePattern = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)
	// repository components lowercase, never a leading -
	imageRefPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?(:[0-9]{1,5})?(/[a-z0-9]([a-z0-9._-]*[a-z0-9])?)*` +
		`:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}@sha256:[0-9a-f]{64}$`)
)

// ComposeProject: abox-ID, the project removal takes down; "" without a Compose file. Units, hooks and checks get
// COMPOSE_PROJECT_NAME (and ABOX_BRIDGE, composenet.go), and commands may name no other.
func (m *Manifest) ComposeProject() string {
	if m == nil || m.Compose == "" {
		return ""
	}
	return "abox-" + m.ID
}

// ComposePath: m's Compose file (COMPOSE_FILE); "" without one or when recorded.
func (m *Manifest) ComposePath() string {
	if m == nil || m.Compose == "" || m.Dir == "" {
		return ""
	}
	return path.Join(m.Dir, m.Compose)
}

const (
	// ComposeProjectEnv and ComposeFileEnv: what Compose reads when a command gives no -p or -f.
	ComposeProjectEnv = "COMPOSE_PROJECT_NAME"
	ComposeFileEnv    = "COMPOSE_FILE"
	// DockerConfigEnv: the Docker CLI's folder, in the unit's private /tmp (ProtectHome=yes hides its home).
	DockerConfigEnv     = "DOCKER_CONFIG"
	ComposeDockerConfig = "/tmp/docker"
)

// DockerExtension is the extension that brings the Docker engine: capabilities.docker requires it.
const DockerExtension = "docker"

const (
	ServiceSimple  = "simple"
	ServiceNotify  = "notify"
	ServiceOneshot = "oneshot"

	AsOwn    = "own"
	AsRoot   = "root"
	AsAgents = "agents"

	RestartOnFailure = "on-failure"
	RestartAlways    = "always"
	RestartNo        = "no"

	CommandWordsMax   = 64
	ServiceTimeoutMax = 3600
)

var (
	ServiceTypes    = []string{ServiceSimple, ServiceNotify, ServiceOneshot}
	ServiceAccounts = []string{AsOwn, AsRoot, AsAgents}
	ServiceRestarts = []string{RestartOnFailure, RestartAlways, RestartNo}
)

var (
	servicePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)
	// a command's first word, filled: no quote, specifier, variable or space reaches systemd
	commandPathPattern = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	// a unit an apt package ships (docker.service)
	packagedUnitPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9@._-]*\.(service|socket|timer)$`)
)

var servicePlaceholders = []string{"agents.home", "agents.uid", "ext.dir", "node"}

// serviceEnvReserved: variables systemd, the loader or abox reads; a service never sets them.
var (
	serviceEnvReserved         = []string{"PATH", "HOME", "CREDENTIALS_DIRECTORY", "NOTIFY_SOCKET"}
	serviceEnvReservedPrefixes = []string{"LD_", "LISTEN_", "SYSTEMD_", "ABOX_"}
)

// Account is the service's as, own by default.
func (s Service) Account() string {
	if s.As == "" {
		return AsOwn
	}
	return s.As
}

// Kind is the service's type, simple by default.
func (s Service) Kind() string {
	if s.Type == "" {
		return ServiceSimple
	}
	return s.Type
}

// ServiceNames: the services' names, sorted.
func (m *Manifest) ServiceNames() []string { return sortedKeys(m.Services) }

// UnitBase: abox-ID or abox-ID-NAME.
func (m *Manifest) UnitBase(name string) string {
	if name == m.ID {
		return unitNamespace(m.ID)
	}
	return unitNamespace(m.ID) + "-" + name
}

func (m *Manifest) agentsUnitBase(name string) string {
	if name == m.ID {
		return m.ID
	}
	return m.ID + "-" + name
}

// ServiceUnits: the system units generated, sorted: each .service and each provided contract's socket.
func (m *Manifest) ServiceUnits() []string {
	var out []string
	for name := range m.Services {
		if m.userService(name) {
			continue
		}
		out = append(out, m.UnitBase(name)+".service")
	}
	out = append(out, m.SocketUnits()...)
	slices.Sort(out)
	return out
}

// AgentsServiceUnits: the agents' user units, sorted.
func (m *Manifest) AgentsServiceUnits() []string {
	var out []string
	for name := range m.Services {
		if m.userService(name) {
			out = append(out, m.agentsUnitBase(name)+".service")
		}
	}
	slices.Sort(out)
	return out
}

func (m *Manifest) checkServices(p *problems, has Payload) {
	for _, name := range sortedKeys(m.Services) {
		s, at := m.Services[name], "services."+name
		if !servicePattern.MatchString(name) {
			p.add("services: %q is not a service name (lowercase letters, digits and -, a letter first, 24 at most)", name)
			continue
		}
		agents := m.userService(name) // an agents' provider names its endpoint
		switch {
		case s.Run == nil && m.Entry == "":
			p.add("%s", noEntry(at, "run"))
		case s.Run != nil:
			m.checkCommand(p, at+".run", s.Run, has, s.Models, agents)
		}
		if s.Stop != nil {
			m.checkCommand(p, at+".stop", s.Stop, has, nil, agents)
		}
		for _, k := range []struct {
			key, value string
			values     []string
		}{
			{"type", s.Type, ServiceTypes}, {"as", s.As, ServiceAccounts}, {"restart", s.Restart, ServiceRestarts},
		} {
			if k.value != "" && !slices.Contains(k.values, k.value) {
				p.add("%s.%s %q must be %s", at, k.key, k.value, orList(k.values))
			}
		}
		if s.Type == ServiceOneshot && s.Restart == RestartAlways {
			p.add("%s: systemd refuses restart always for a oneshot service. Use on-failure or no", at)
		}
		if s.Account() == AsAgents {
			if s.Network {
				p.add("%s.network: an agents' service has the agents' own network (network is for a system service)", at)
			}
			// an agents' provider is a system unit loading its own credentials (the harness server password)
			if len(s.Credentials) > 0 && !m.agentsProvider(name) {
				p.add("%s.credentials: an agents' service reads no credential (the agents never see them)", at)
			}
			if len(s.Models) > 0 {
				p.add("%s.models: an agents' service reads no provider key (the agents never see them)", at)
			}
			if strings.HasPrefix(m.ID, "dev-") {
				// apply/devunits.go removes dev-*.service user units at every apply
				p.add("%s: an extension whose id starts with dev- cannot have an agents' service, because abox removes the dev-*.service user units at every apply", at)
			}
		} else if s.Delegate {
			p.add("%s.delegate is for an agents' service (as agents: their rootless containers)", at)
		}
		for _, k := range sortedKeys(s.Env) {
			switch {
			case !envPattern.MatchString(k):
				p.add("%s.env: %s is not a variable name (capital letters, digits and _)", at, k)
			case serviceEnvIsReserved(k):
				p.add("%s.env: %s is read by systemd, the loader or abox (PATH, HOME, LD_*, CREDENTIALS_DIRECTORY, NOTIFY_SOCKET, LISTEN_*, SYSTEMD_*, ABOX_*), so a service cannot set it", at, k)
			case k == ComposeProjectEnv:
				p.add("%s.env: %s belongs to abox (abox-%s, the project that the extension's removal takes down), so a service cannot set it", at, k, m.ID)
			case k == ComposeFileEnv:
				p.add("%s.env: %s belongs to abox (the extension's %s), so a service cannot set it", at, k, ComposeFile)
			case k == DockerConfigEnv && m.Compose != "":
				p.add("%s.env: %s belongs to abox for a Compose extension (%s, in the unit's private /tmp), so a service cannot set it", at, k, ComposeDockerConfig)
			}
			if i := strings.IndexFunc(s.Env[k], isControl); i >= 0 {
				p.add("%s.env.%s holds the control character %U", at, k, []rune(s.Env[k][i:])[0])
			}
			if err := checkServicePlaceholders(s.Env[k], m, s.Models, agents); err != nil {
				p.add("%s.env.%s: %v", at, k, err)
			}
		}
		for i, name := range s.Models {
			switch _, ok := m.Models[name]; {
			case !ok:
				p.add("%s.models: %q is not one of the extension's models", at, name)
			case slices.Index(s.Models, name) != i:
				p.add("%s.models: %s is given twice", at, name)
			}
		}
		for _, c := range s.Credentials {
			if _, ok := m.Credentials[c]; !ok {
				p.add("%s.credentials: %q is not one of the extension's credentials", at, c)
			}
		}
		if s.Timeout < 0 || s.Timeout > ServiceTimeoutMax {
			p.add("%s.timeout must be 0-%d seconds", at, ServiceTimeoutMax)
		}
	}
}

// checkCommand: an argv abox runs: 1-64 words, no control character; first word a plain absolute path outside abox's
// tree and state, {{node}}, or {{ext.dir}}/FILE; only service placeholders and the listed models'; a Compose command
// names no project but abox-ID.
func (m *Manifest) checkCommand(p *problems, at string, words []string, has Payload, models []string, agents bool) {
	switch {
	case len(words) == 0:
		p.add("%s is empty. Give the command and its arguments", at)
		return
	case len(words) > CommandWordsMax:
		p.add("%s has %d words (%d at most)", at, len(words), CommandWordsMax)
	}
	for n, w := range words {
		if i := strings.IndexFunc(w, isControl); i >= 0 {
			p.add("%s[%d] holds the control character %U: one word, no control character", at, n, []rune(w[i:])[0])
		}
		if err := checkServicePlaceholders(w, m, models, agents); err != nil {
			p.add("%s[%d]: %v", at, n, err)
		}
	}
	if w, name, unknown, ok := composeProjectWord(words); unknown {
		p.add("%s: %q is not one of Compose's global flags, which abox reads up to the subcommand to find the project. Drop it or move it after the subcommand", at, w)
	} else if ok && name != "abox-"+m.ID {
		p.add("%s: %q names the Compose project %q. An extension's project is abox-%s, which abox sets as %s and takes down when the extension is removed. Drop the word", at, w, name, m.ID, ComposeProjectEnv)
	}
	if w := publishWord(words); w != "" {
		p.add("%s: %q publishes a port on every address. Declare the port in compose.yaml's ports instead, bound to 127.0.0.1", at, w)
	}
	first := words[0]
	rel, inFolder := strings.CutPrefix(first, "{{ext.dir}}/")
	switch {
	case first == "{{node}}": // its program is checkNodePrograms'
	case inFolder && (!cleanRelative(rel) || !plainPath.MatchString(rel)):
		p.add("%s: %q must be {{ext.dir}}/FILE, a plain path inside the extension's folder", at, first)
	case inFolder && !has(rel):
		p.add("%s: %s %s", at, rel, missingWords(rel))
	case inFolder:
	case !commandPathPattern.MatchString(first) || path.Clean(first) != first:
		p.add("%s: the first word %q must be a plain absolute path (letters, digits, '.', '_', '-' and '/', as in /usr/bin/NAME), {{node}} or {{ext.dir}}/FILE", at, first)
	case inAboxTree(m.ID, first):
		p.add("%s: %q is in abox's tree or state (/opt/abox/ but /opt/abox/tools/%s/, /etc/abox/ but /etc/abox/ext/%s/, /var/lib/abox/). A service runs its own programs, never abox's", at, first, m.ID, m.ID)
	}
}

var composeGlobalValued = []string{"-f", "--file", "-p", "--project-name", "--profile", "--project-directory",
	"--env-file", "--ansi", "--progress", "--parallel"}

var composeGlobalBare = []string{"--all-resources", "--compatibility", "--dry-run", "--verbose"}

// composeProjectWord reads a compose command's global flags up to the subcommand and returns the first that names the
// project, with the name. After the subcommand nothing is read (run -p publishes a port); an unknown flag sets unknown
// (fail closed). It checks declared words only: a script can still name another project.
func composeProjectWord(words []string) (word, name string, unknown, ok bool) {
	at := slices.IndexFunc(words, func(w string) bool { return w == "compose" || path.Base(w) == "docker-compose" })
	if at < 0 {
		return "", "", false, false
	}
	for i := at + 1; i < len(words); i++ {
		w := words[i]
		if !strings.HasPrefix(w, "-") {
			return "", "", false, false // the subcommand
		}
		if slices.Contains(composeGlobalBare, w) {
			continue
		}
		flag, value, joined := composeFlag(w)
		if flag == "" {
			return w, "", true, true
		}
		if !joined {
			if i+1 >= len(words) {
				value = ""
			} else {
				i++
				value = words[i]
			}
		}
		if flag == "-p" || flag == "--project-name" {
			return w, value, false, true
		}
	}
	return "", "", false, false
}

var publishFlags = []string{"-p", "--publish", "-P", "--publish-all", "--service-ports"}

// publishWord: the first port-publishing word after a docker or Compose run/create subcommand, "" for none. Every later
// word is read, the container's command's too (fail closed). Declared words only.
func publishWord(words []string) string {
	sub := -1
	if at := slices.IndexFunc(words, func(w string) bool { return w == "compose" || path.Base(w) == "docker-compose" }); at >= 0 {
		for i := at + 1; i < len(words); i++ {
			if !strings.HasPrefix(words[i], "-") {
				sub = i
				break
			}
			if flag, _, joined := composeFlag(words[i]); flag != "" && !joined {
				i++
			}
		}
		if sub < 0 || words[sub] != "run" && words[sub] != "create" {
			return ""
		}
	} else if path.Base(words[0]) == "docker" {
		sub = slices.IndexFunc(words, func(w string) bool { return w == "run" || w == "create" })
		if sub < 0 {
			return ""
		}
	} else {
		return ""
	}
	for _, w := range words[sub+1:] {
		flag, _, _ := strings.Cut(w, "=")
		if slices.Contains(publishFlags, flag) || strings.HasPrefix(w, "-p") && !strings.HasPrefix(w, "--") {
			return w
		}
	}
	return ""
}

// composeFlag splits a word into a composeGlobalValued flag and its inline value; flag "" otherwise.
func composeFlag(w string) (flag, value string, joined bool) {
	for _, f := range composeGlobalValued {
		rest, cut := strings.CutPrefix(w, f)
		switch {
		case !cut:
		case rest == "":
			return f, "", false
		case strings.HasPrefix(rest, "="):
			return f, rest[1:], true
		case len(f) == 2:
			return f, rest, true
		}
	}
	return "", "", false
}

func inAboxTree(id, p string) bool {
	under := func(dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
	switch {
	case under("/opt/abox"):
		return !strings.HasPrefix(p, "/opt/abox/tools/"+id+"/")
	case under("/etc/abox"):
		return !strings.HasPrefix(p, "/etc/abox/ext/"+id+"/")
	}
	return under("/var/lib/abox")
}

// checkServicePlaceholders: value's placeholders are a service's; {{models.…}} only for the listed models;
// {{provides.K}} only for a socket contract the extension provides, never in an agents' user unit.
func checkServicePlaceholders(value string, m *Manifest, models []string, agents bool) error {
	for _, found := range placeholderRe.FindAllStringSubmatch(value, -1) {
		name := found[1]
		switch {
		case slices.Contains(servicePlaceholders, name):
		case strings.HasPrefix(name, "provides."):
			k := strings.TrimPrefix(name, "provides.")
			switch _, provides := m.Provides[k]; {
			case agents:
				return fmt.Errorf("{{%s}}: an agents' service cannot provide a contract. Only a system service can", name)
			case !provides:
				return fmt.Errorf("{{%s}}: the extension does not provide %s (provides.%s)", name, k, k)
			case !m.Socketed(k):
				return fmt.Errorf("{{%s}}: %s's endpoint is its URL (provides.%s.url), no socket", name, k, k)
			}
		case strings.HasPrefix(name, "options."):
			if _, ok := lookupOption(m.Options, strings.TrimPrefix(name, "options.")); !ok {
				return fmt.Errorf("{{%s}} names no option (a string, number or boolean one)", name)
			}
		case strings.HasPrefix(name, "images."):
			if _, ok := m.Images()[strings.TrimPrefix(name, "images.")]; !ok {
				return fmt.Errorf("{{%s}} names no image of capabilities.docker.images", name)
			}
		case strings.HasPrefix(name, "models."):
			model, field, _ := strings.Cut(strings.TrimPrefix(name, "models."), ".")
			switch {
			case !slices.Contains(ModelFields, field):
				return fmt.Errorf("{{%s}}: a model's placeholder is {{models.NAME.FIELD}}, FIELD one of %s", name, strings.Join(ModelFields, ", "))
			case !slices.Contains(models, model):
				return fmt.Errorf("{{%s}}: only a service's run and env take a model's placeholders, of a model its models lists", name)
			}
		default:
			return fmt.Errorf("{{%s}} is not a service's placeholder ({{options.NAME}}, {{images.NAME}}, {{agents.home}}, {{agents.uid}}, {{ext.dir}}, {{node}}, {{provides.CONTRACT}}, and in a service's run and env {{models.NAME.FIELD}})", name)
		}
	}
	return nil
}

func serviceEnvIsReserved(name string) bool {
	return slices.Contains(serviceEnvReserved, name) ||
		slices.ContainsFunc(serviceEnvReservedPrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

func checkPackagedUnits(p *problems, pk *Packages) {
	for _, u := range pk.Units {
		switch {
		case !packagedUnitPattern.MatchString(u):
			p.add("packages.units: %q is not a unit's name (NAME.service, NAME.socket or NAME.timer)", u)
		case unitBase(u) == "abox" || strings.HasPrefix(u, "abox-"):
			p.add("packages.units: %q belongs to abox (abox-*). A packaged unit must come from one of the packages", u)
		}
	}
	if len(pk.Units) > 0 && len(pk.Apt) == 0 {
		p.add("packages.units: a packaged unit comes with packages.apt (one of its packages ships it)")
	}
}

func (m *Manifest) checkCapabilities(p *problems) {
	c := m.Capabilities
	if c == nil || c.Docker == nil {
		return
	}
	if m.ID != DockerExtension && !slices.Contains(m.Requires, DockerExtension) {
		p.add("capabilities.docker: the extension must require %s (\"requires\": [\"%s\"])", DockerExtension, DockerExtension)
	}
	for _, name := range sortedKeys(c.Docker.Images) {
		ref := c.Docker.Images[name]
		if !imageNamePattern.MatchString(name) {
			p.add("capabilities.docker.images: %q is not an image's name (lowercase letters and _, a letter first, 32 at most)", name)
		}
		if !imageRefPattern.MatchString(ref) {
			p.add("capabilities.docker.images.%s %q is not REPO:TAG@sha256:DIGEST (a tag and a digest of 64 lowercase hex digits)", name, ref)
		} else if host := localRegistry(ref); host != "" {
			p.add("capabilities.docker.images.%s %s", name, localRegistryRule(host))
		}
	}
}
