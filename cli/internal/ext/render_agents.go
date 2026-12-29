package ext

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// AgentsAccount: the agents' account and PATH's first folders, for a system unit run as them.
type AgentsAccount struct {
	User, Group string
	Path        []string
	// Env: the extensions' agents.env, filled.
	Env map[string]string
	// AdminHome: hidden from the provider (InaccessiblePaths=-).
	AdminHome string
	// DevHome: the person's account's home, hidden too ("-": a box without the account still starts; "" none).
	DevHome string
	// Limits: the provider's MemoryMax=, TasksMax=, CPUQuota= (box.UnitLimitsOf).
	Limits box.UnitLimits
	// Skills: the root-owned skills store, bound read-only at HOME/.agents/skills so no rename in the agents' home
	// changes what a run reads ("" none).
	Skills string
	// ProviderEnv: provider-env's path as ABOX_PROVIDER_ENV ("" none). Not an EnvironmentFile=: its lines are `NAME
	// credential`, which the harness resolves.
	ProviderEnv string
	// HarnessPort: ABOX_HARNESS_PORT for a ServesPort harness (ABOX_ is reserved from manifests); 0 none.
	HarnessPort int
	// Hidden: the other harnesses' own paths in the home and their folders under /run, denied to a harness's units
	// (Catalog.HiddenFrom and HiddenRun).
	Hidden []string
	// Walled: a harness's units see no credentials' folder but their own (CredentialsWall, under Root: the box's root,
	// "" on a box).
	Walled bool
	Root   string
}

// agentsProviderSandbox: the agents' powers in a read-only system, home writable, the admin's home hidden, the server
// limits, and no listening on the box's own ports but the harness's (own; 0 none); a harness's unit (named unit) sees
// no credentials' folder but its own.
func (a AgentsAccount) sandbox(home string, own int, unit string) []string {
	l := a.Limits
	out := []string{"NoNewPrivileges=yes", "PrivateTmp=yes", "PrivateDevices=yes", "ProtectSystem=strict",
		"ProtectHome=read-only", "ReadWritePaths=" + home, "InaccessiblePaths=-" + a.AdminHome,
		"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectControlGroups=yes", "ProtectProc=invisible",
		"ProcSubset=pid", "RestrictSUIDSGID=yes", "RestrictRealtime=yes", "LockPersonality=yes", "RestrictNamespaces=yes",
		"SystemCallArchitectures=native", "CapabilityBoundingSet=", "AmbientCapabilities=", "RemoveIPC=yes",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
		"MemoryMax=" + l.ServerMemory, "TasksMax=" + l.ServerTasks, "CPUQuota=" + l.ServerCPU}
	out = append(out, bindDeny(own)...)
	if a.DevHome != "" {
		out = append(out, "InaccessiblePaths=-"+a.DevHome)
	}
	for _, p := range a.Hidden {
		out = append(out, "InaccessiblePaths=-"+p)
	}
	if a.Walled {
		out = append(out, box.CredentialsWall(a.Root, unit)...)
	}
	if a.Skills != "" {
		// "-": a missing store skips (the doctor says it), not a failed unit
		out = append(out, "BindReadOnlyPaths=-"+a.Skills+":"+home+"/.agents/skills")
	}
	return out
}

// The box's own loopback ports: the agents' harness (49380, ABOX_HARNESS_PORT's default), the web, the secrets proxy,
// the gateway and the person's server (box.DevHarnessPort).
const boxPortsFirst, boxPortsLast = 49380, box.DevHarnessPort

// bindDeny: SocketBindDeny= for each of the box's own ports but own, on IPv4 and IPv6. A second wall only: systemd
// applies it when it is built with its BPF framework (Debian 12's and Ubuntu 24.04's are not, and ignore it), and the
// agents' other units have none. What keeps an agent off a port is that root's systemd holds it in a socket unit (the
// web, the secrets proxy, the gateway) or that the caller checks who listens (the person's server).
func bindDeny(own int) []string {
	var spans [][2]int
	if own >= boxPortsFirst && own <= boxPortsLast {
		spans = [][2]int{{boxPortsFirst, own - 1}, {own + 1, boxPortsLast}}
	} else {
		spans = [][2]int{{boxPortsFirst, boxPortsLast}}
	}
	var out []string
	for _, family := range []string{"ipv4", "ipv6"} {
		for _, s := range spans {
			switch {
			case s[0] == s[1]:
				out = append(out, "SocketBindDeny="+family+":tcp:"+strconv.Itoa(s[0]))
			case s[0] < s[1]:
				out = append(out, "SocketBindDeny="+family+":tcp:"+strconv.Itoa(s[0])+"-"+strconv.Itoa(s[1]))
			}
		}
	}
	return out
}

// providerAccount: the agents' account (a harness: its own group first, HarnessGroup), home and PATH (the core's after
// the extensions'), ABOX_TREE (never a manifest's), agents.env, and their 0700 /run/ID kept across stops.
func (r renderer) providerAccount() []string {
	dirs := append(slices.Clone(r.in.Agents.Path), CorePath(r.in.Tree)...)
	env := func(kv string) string { return `Environment="` + envEscaper.Replace(kv) + `"` }
	out := []string{"User=" + r.in.Agents.User, "Group=" + r.in.Agents.Group}
	if IsHarness(r.m) {
		out = []string{"User=" + r.in.Agents.User, "Group=" + HarnessGroup(r.m.ID), "SupplementaryGroups=" + r.in.Agents.Group}
	}
	out = append(out, "WorkingDirectory="+r.in.Values.Home+"/workspace", env("ABOX_TREE="+r.in.Tree),
		env("HOME="+r.in.Values.Home), env("XDG_RUNTIME_DIR=/run/user/"+r.in.Values.UID), env("PATH="+strings.Join(dirs, ":")))
	for _, k := range sortedKeys(r.in.Agents.Env) {
		out = append(out, env(k+"="+r.in.Agents.Env[k]))
	}
	if r.in.Agents.ProviderEnv != "" {
		out = append(out, env(ProviderEnvVar+"="+r.in.Agents.ProviderEnv))
	}
	if port := r.servedPort(); port > 0 {
		out = append(out, env(HarnessPortVar+"="+strconv.Itoa(port)))
	}
	return append(out, "RuntimeDirectory="+r.m.ID, "RuntimeDirectoryMode=0700", "RuntimeDirectoryPreserve=yes")
}

// HarnessGroup: abox-harness-ID, a release harness's units' primary group. Every harness runs as the agents' account,
// and the kernel lets a process read another's /proc/PID/root and /proc/PID/environ (and ProtectProc=invisible show it
// at all) only when their uids and gids match: a group of its own per harness keeps each out of the other's processes.
// The agents' group stays a supplementary one, so whatever that group reads still reads.
func HarnessGroup(id string) string { return "abox-harness-" + id }

// CoreGroups: the groups install and update make and uninstall removes: each socket contract's (ProviderGroups), then
// each release harness's (HarnessGroup), installed or not, so no unit's text waits on an extension.
func CoreGroups() []string {
	out := slices.Clone(ProviderGroups)
	for _, id := range box.HarnessIDs() {
		out = append(out, HarnessGroup(id))
	}
	return out
}

// servedPort: the agents' harness port a ServesPort harness listens on; 0 none.
func (r renderer) servedPort() int {
	if r.in.Agents.HarnessPort > 0 && ServesPort(r.m) {
		return r.in.Agents.HarnessPort
	}
	return 0
}

// CorePath: the core's PATH folders, after the extensions' agents.path.
func CorePath(tree string) []string {
	return []string{tree + "/bin", path.Dir(NodeBin(tree)), "/usr/local/bin", "/usr/bin", "/bin"}
}

const ProviderEnvVar = "ABOX_PROVIDER_ENV"

const HarnessPortVar = "ABOX_HARNESS_PORT"

// An agents' provider's lifecycle.
const (
	providerRestartSec     = 5
	providerTimeoutStopSec = 30
)

// startLimit: the harness retries forever: agentd waits on it, and nothing else restarts it once failed.
func (r renderer) startLimit() []string {
	if r.agentsProvider() {
		return []string{"StartLimitIntervalSec=0"}
	}
	return []string{"StartLimitIntervalSec=" + strconv.Itoa(unitStartLimitInterval),
		"StartLimitBurst=" + strconv.Itoa(unitStartLimitBurst)}
}

func (r renderer) restartSec() int {
	if r.agentsProvider() {
		return providerRestartSec
	}
	return unitRestartSec
}

// stopTimeout: killed 30 s after a stop (systemd's default 90 s).
func (r renderer) stopTimeout() []string {
	if r.agentsProvider() {
		return []string{"TimeoutStopSec=" + strconv.Itoa(providerTimeoutStopSec)}
	}
	return nil
}
