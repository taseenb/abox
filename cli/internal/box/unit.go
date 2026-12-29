package box

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// WebUnit is the unit of the web UI, and WebSocketUnit the socket that holds its port: systemd binds it as root, so no
// other account can take the port while the server is down.
const (
	WebUnit       = "abox-web.service"
	WebSocketUnit = "abox-web.socket"
)

// GatewaySocketUnit holds the git gateway's port (GatewayAddr) for GatewayUnit, as WebSocketUnit does for the web.
const GatewaySocketUnit = "abox-gateway.socket"

// BackupServiceUnit is the nightly `abox backup --scheduled` (BackupTimerUnit, enabled per backup.scheduled).
const (
	BackupServiceUnit = "abox-backup.service"
	BackupTimerUnit   = "abox-backup.timer"
)

// Restarts that wait for 0 runs in flight: a restart owed while runs are in flight is listed in RestartOwedFile;
// agentd queues new runs while it exists and, once none is in flight, writes IdleFile. RestartOwedPathUnit then starts
// RestartOwedServiceUnit (root, `abox restart-owed`), which trusts neither file and checks status.json itself.
const (
	RestartOwedPathUnit    = "abox-restart-owed.path"
	RestartOwedServiceUnit = "abox-restart-owed.service"
)

// ExtSliceUnit holds every system service abox writes from an extension's manifest (their Slice=). It is a child of
// system.slice (systemd reads a slice's place from its name: abox-ext.slice would sit under abox.slice, beside
// system.slice, where its weight would rank it against nothing), so its CPUWeight= and IOWeight= of 50 rank the
// extensions below each core unit (the default 100) under load.
const ExtSliceUnit = "system-aboxext.slice"

// FirewallUnit loads abox's own nftables table (FirewallFile in the tree), which keeps the extensions, the agents and the
// sessions off the local network; its stop deletes the table.
const FirewallUnit = "abox-firewall.service"

func FirewallFile(tree string) string { return filepath.Join(tree, "config", "firewall.nft") }

// FirewallTable is the table's name, as nft's arguments; FirewallRuleMark begins each rule's comment in it.
var FirewallTable = []string{"inet", "abox"}

const FirewallRuleMark = `comment "abox: `

// FirewallHeld is how the unit gives the table the ids that it holds (an IDSet).
func FirewallHeld(ids string) string { return "held=" + ids }

// AgentdStateDir is agentd's state folder in the service account's home (status.json, state.json, the ledger).
func AgentdStateDir(p Paths) string { return filepath.Join(p.Home, ".local", "state", "abox") }

// AgentdStateFile is a file or folder in agentd's state folder.
func AgentdStateFile(p Paths, name string) string { return filepath.Join(AgentdStateDir(p), name) }

// ProjectRenamesFile holds the projects' renames, root's: agentd reads it at its start and at each reload, and
// its thread records that name a project no longer configured follow the renames to the project's name now.
func ProjectRenamesFile(p Paths) string { return filepath.Join(p.Etc, "project-renames.json") }

func RestartOwedFile(p Paths) string { return filepath.Join(p.Etc, "restart-owed") }

func IdleFile(p Paths) string { return AgentdStateFile(p, "idle") }

type UnitReader interface {
	ReadFile(path string) ([]byte, error)
	ReadDir(path string) ([]fs.DirEntry, error)
}

func UnitFiles(files UnitReader, path string) [][]byte {
	var out [][]byte
	if data, err := files.ReadFile(path); err == nil {
		out = append(out, data)
	}
	entries, err := files.ReadDir(path + ".d")
	if err != nil {
		return out
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".conf") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if data, err := files.ReadFile(filepath.Join(path+".d", name)); err == nil {
			out = append(out, data)
		}
	}
	return out
}

// ListenStreams are a socket unit's addresses: an empty ListenStream= clears those before it.
func ListenStreams(unit [][]byte) []string {
	var out []string
	for _, data := range unit {
		section := ""
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if section != "[Socket]" || !ok || strings.TrimSpace(key) != "ListenStream" {
				continue
			}
			if value = strings.TrimSpace(value); value == "" {
				out = nil
			} else {
				out = append(out, value)
			}
		}
	}
	return out
}

// UnitEnvironment applies the Environment= lines of unit files to vars, as systemd does: space-separated NAME=VALUE,
// optionally quoted, a later one winning, an empty one clearing. Only [Service] is read.
func UnitEnvironment(vars map[string]string, unit []byte) {
	section := ""
	for _, line := range strings.Split(string(unit), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line
			continue
		}
		if section != "[Service]" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "Environment" {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			for k := range vars {
				delete(vars, k)
			}
			continue
		}
		for _, word := range unitWords(value) {
			if name, v, ok := strings.Cut(word, "="); ok && name != "" {
				vars[name] = v
			}
		}
	}
}

func unitWords(s string) []string {
	var words []string
	var cur strings.Builder
	quote := rune(0)
	in := false
	for _, c := range s {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote, in = c, true
		case c == ' ' || c == '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	if in {
		words = append(words, cur.String())
	}
	return words
}

func WebPort(vars map[string]string) (int, bool) {
	n, err := strconv.Atoi(vars["ABOX_WEB_PORT"])
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

type UnitValues struct {
	User, Group, Home, Tree, Etc, LogDir, StateDir, Credstore string
	WebPort                                                   int
	ProviderCredentials                                       string
	// UID is the service account's uid: the units name runtime directories by uid, since %U in a system unit is root's.
	UID                     string
	Agent                   AgentAccount
	Dev                     DevAccount // its home is hidden from the agents' units, agentd and the web
	Web                     WebAccount
	AgentPath               []string
	AgentEnv                map[string]string
	SecretsProxyCredentials string
	Limits                  UnitLimits
	// HarnessUnit: the box's harness's unit, its manifest's ("" none).
	HarnessUnit string
	// HarnessSockets: the harnesses' agent-harness@1 sockets, space-separated: agentd starts after them.
	HarnessSockets string
	// Harness: the box's harness's id ("" none); the runner holds no harness's name.
	Harness string
	// Harnesses: the installed harnesses, ID:ALIAS each, comma-separated (the default first): a run may start on any.
	Harnesses string
	// HarnessEnvPrefixes: the harnesses' env_prefixes, comma-separated (agentd refuses a variable under one).
	HarnessEnvPrefixes string
	// HarnessEnvKeys: the key names under them a repository value may use, comma-separated (HarnessEnvKeys).
	HarnessEnvKeys string
	// RepoHostEnvPrefixes: the repo hosts' env_prefixes, comma-separated (agentd refuses and scrubs a variable under one).
	RepoHostEnvPrefixes string
	// HarnessWall: the lines that deny a unit of no harness every harness's own files (the workspace
	// helper), one a line; the placeholder's line goes when there are none.
	HarnessWall []string
	// HeldIDs: the ids that the firewall keeps off the local network, an IDSet.
	HeldIDs string
}

// agentEnvLine is one Environment= line per extension variable, or the line goes, newline and all, when there are none.
const agentEnvLine = "__ABOX_AGENT_ENV__\n"

// harnessWallLine is HarnessWall's lines, or the line goes, newline and all, when there are none.
const harnessWallLine = "__ABOX_HARNESS_WALL__\n"

func lines(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return strings.Join(l, "\n") + "\n"
}

func agentEnv(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(`Environment="` + k + "=" + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(env[k]) + "\"\n")
	}
	return b.String()
}

func agentPath(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	return strings.Join(dirs, ":") + ":"
}

func UnitValuesOf(p Paths) UnitValues {
	return UnitValues{
		User: p.User, Group: p.Group, Home: p.Home, Tree: p.Tree, Etc: p.Etc, LogDir: p.LogDir,
		StateDir: p.StateDir, Credstore: p.Credstore,
		WebPort: p.WebPort,
		UID:     p.UID, Agent: AgentAccountOf(p, nil, nil), Dev: DevAccountOf(p, nil, nil), Web: WebAccountOf(p, nil, nil),
	}
}

// RenderUnit replaces every placeholder in order (a value holding a later placeholder has it replaced too).
func RenderUnit(template string, v UnitValues) string {
	text := template
	limits := v.Limits.orFixed()
	for _, r := range [][2]string{
		{"__ABOX_USER__", v.User},
		{"__ABOX_GROUP__", v.Group},
		{"__ABOX_HOME__", v.Home},
		{"__ABOX_TREE__", v.Tree},
		{"__ABOX_ETC__", v.Etc},
		{"__ABOX_LOG_DIR__", v.LogDir},
		{"__ABOX_STATE_DIR__", v.StateDir},
		{"__ABOX_CREDSTORE__", v.Credstore},
		{"__ABOX_WEB_PORT__", strconv.Itoa(v.WebPort)},
		{"__ABOX_PROVIDER_CREDENTIALS__", v.ProviderCredentials},
		// names are replaced in order: none may contain an earlier one
		{"__ABOX_UID__", v.UID},
		{"__ABOX_AGENT_USER__", v.Agent.User},
		{"__ABOX_AGENT_GROUP__", v.Agent.Group},
		{"__ABOX_AGENT_HOME__", v.Agent.Home},
		{"__ABOX_AGENT_UID__", v.Agent.UID},
		{"__ABOX_DEV_HOME__", v.Dev.Home},
		{"__ABOX_DEV_USER__", v.Dev.User},
		{"__ABOX_DEV_GROUP__", v.Dev.Group},
		{"__ABOX_DEV_UID__", v.Dev.UID},
		{"__ABOX_AGENT_PATH__", agentPath(v.AgentPath)},
		{agentEnvLine, agentEnv(v.AgentEnv)},
		{harnessWallLine, lines(v.HarnessWall)},
		{"__ABOX_SECRETS_PROXY_CREDENTIALS__", v.SecretsProxyCredentials},
		{"__ABOX_LIMIT_SERVER_MEMORY__", limits.ServerMemory},
		{"__ABOX_LIMIT_SERVER_CPU__", limits.ServerCPU},
		{"__ABOX_LIMIT_SERVER_TASKS__", limits.ServerTasks},
		{"__ABOX_LIMIT_HELPER_CONNECTIONS__", limits.HelperConnections},
		{"__ABOX_LIMIT_HELPER_MEMORY__", limits.HelperMemory},
		{"__ABOX_LIMIT_HELPER_CPU__", limits.HelperCPU},
		{"__ABOX_LIMIT_AGENTD_TASKS__", limits.AgentdTasks},
		{"__ABOX_WEB_USER__", v.Web.User},
		{"__ABOX_WEB_GROUP__", v.Web.Group},
		{"__ABOX_HARNESS_SOCKETS__", v.HarnessSockets},
		{"__ABOX_HARNESS_UNIT__", v.HarnessUnit},
		{"__ABOX_HARNESS__", v.Harness},
		{"__ABOX_HARNESSES__", v.Harnesses},
		{"__ABOX_HARNESS_ENV_PREFIXES__", v.HarnessEnvPrefixes},
		{"__ABOX_HARNESS_ENV_KEYS__", v.HarnessEnvKeys},
		{"__ABOX_REPO_HOST_ENV_PREFIXES__", v.RepoHostEnvPrefixes},
		{"__ABOX_FIREWALL_HELD__", FirewallHeld(v.HeldIDs)},
	} {
		text = strings.ReplaceAll(text, r[0], r[1])
	}
	return text
}
