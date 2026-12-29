package ext

import (
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
)

// Every extension's sandbox: hooks run as root (as the agents for data in their home: Account) in a transient unit with
// SandboxProfile's properties; each system service carries the same lines (RenderUnits). /run, /var/lib and /var/backups are allow-lists (an empty read-only
// tmpfs, the extension's own folders bound back), so no root-control socket and no other extension's data is reachable;
// the bounding set closes /proc/1/root. A unit's text depends on its own manifest only.

const SandboxDump = "/run/abox-hook/dump"

const SandboxRuntimeMax = 1800

const SandboxUMask = "UMask=0077"

const PrivatePIDsSince = 257

// SandboxHost: a private PID namespace where systemd has PrivatePIDs= (252 and 255 keep the process table in view:
// docs/security-extensions.md), the homes hidden by name beside ProtectHome=, and the box's name servers that the address lists
// would close (OpenResolvers).
type SandboxHost struct {
	PrivatePIDs bool
	Homes       []string
	Resolvers   []string
}

// SandboxCapabilities: what a root setup needs, never CAP_SYS_ADMIN or CAP_SYS_PTRACE; the set closes /proc/1/root. No
// CAP_SETUID/CAP_SETGID (another uid could read that account's processes, which are in view) and no CAP_KILL (it could
// signal agentd or the harness server).
var SandboxCapabilities = []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_DAC_READ_SEARCH", "CAP_FOWNER", "CAP_FSETID",
	"CAP_NET_BIND_SERVICE"}

var sandboxFlags = []string{"NoNewPrivileges=yes", "PrivateTmp=yes", "PrivateDevices=yes", "ProtectHome=yes",
	"ProtectSystem=strict", "ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes",
	"ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes", "RestrictNamespaces=yes", "RestrictSUIDSGID=yes",
	"RestrictRealtime=yes", "LockPersonality=yes", "SystemCallArchitectures=native"}

// SandboxSyscalls: an ordinary service's system calls only; any other fails with EPERM (no kill).
var SandboxSyscalls = []string{"SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM"}

// SandboxStubs: systemd-resolved's, open (an allow wins over a deny) on a box whose resolv.conf names them, on every
// port: a listener on all addresses answers there too. Another loopback resolver resolves nothing.
var SandboxStubs = []string{"127.0.0.53", "127.0.0.54"}

// addressFilter: a networked unit's families and address lists. Even with the network, box.OwnRanges and box.LANRanges
// are denied, as numeric prefixes: systemd-run (259) refuses the names a unit file takes. The deny also drops inbound
// from those addresses (a networked service serves loopback only through a socket unit, whose passed socket is not
// filtered). A neighbour's or the box's own public address is not denied. resolvers are the box's name servers (OpenResolvers), open by
// their own address; deny and allow are the caller's own.
func addressFilter(resolvers, deny, allow []string) []string {
	out := []string{"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"IPAddressDeny=" + strings.Join(slices.Concat(box.OwnRanges, box.LANRanges, deny), " ")}
	if allowed := slices.Concat(resolvers, allow); len(allowed) > 0 {
		out = append(out, "IPAddressAllow="+strings.Join(allowed, " "))
	}
	return out
}

type Sandbox struct {
	P        box.Paths
	Tree     string
	DataDirs []string
	// HomeDirs: a data hook's folders in the agents' home, each bound where it exists; Account: the agents', which that hook
	// runs as.
	HomeDirs []string
	Account  HookAccount
	// Check: a command check's sandbox (abox doctor): data folders bound read-only, none made.
	Check bool
	// ConfigDir: a harness's config folder (HarnessConfigDir), bound read-only into its command checks; "" otherwise.
	ConfigDir string
	// Reads: a command check's copies of the files it reads, COPY:PATH, bound read-only at PATH.
	Reads []string
	Dump  string
	// Docker: capabilities.docker: the root Docker socket is bound in for hooks and services.
	Docker bool
	// Consumed: the core contracts a service consumes, each one's folder bound read-only (consumes.go); a service's only.
	Consumed []string
	Host     SandboxHost
	// RuntimeMax: RuntimeMaxSec= in seconds; 0 is a hook's SandboxRuntimeMax. A check's is its timeout.
	RuntimeMax int
}

type sandboxSetting struct {
	key    string
	values []string
}

// settings: the sandbox's list settings. unit is set for a service; credentials names the unit whose credentials'
// folder is bound in ("" none); own is a service on the extension's own account, whose /run/ID and state folder systemd
// mounts itself: binding the host's (a link into /run/private or /var/lib/private) fails the start at NAMESPACE under
// the read-only tmpfs. Data folders are bound back read-write for a hook (which makes them) and a service (dashed: a
// data dir deleted by hand must not fail a boot start, 226), read-only and dashed for a check. Hooks and checks also
// see /var/lib/dpkg (world-readable) for package queries; services do not.
func (s Sandbox) settings(m *Manifest, unit bool, credentials string, own bool) []sandboxSetting {
	root := s.P.Root
	var binds []string
	if !own {
		binds = append(binds, "-"+root+"/run/"+m.ID)
	}
	data := s.DataDirs
	if state := m.StateDir(); own && state != "" {
		data = slices.DeleteFunc(slices.Clone(data), func(d string) bool { return under(d, root+state) })
	}
	switch {
	case s.Check:
	case unit:
		binds = append(binds, dashed(data)...)
	default:
		binds = append(append(binds, data...), dashed(s.HomeDirs)...)
	}
	if s.Dump != "" && !unit {
		binds = append(binds, s.Dump+":"+SandboxDump)
	}
	if s.Docker {
		binds = append(binds, "-"+root+"/run/docker.sock")
	}
	readOnly := append(dashed([]string{root + "/run/systemd/journal", root + "/run/systemd/notify",
		root + "/run/systemd/resolve", root + "/run/systemd/userdb"}), s.Tree, "-"+s.P.Etc+"/ext/"+m.ID)
	for _, k := range s.Consumed {
		readOnly = append(readOnly, "-"+root+SvcFolder(k))
	}
	if credentials != "" {
		// /run is an empty read-only tmpfs: bind the folder systemd decrypts the credentials into
		readOnly = append(readOnly, "-"+root+"/run/credentials/"+credentials)
	}
	if !unit {
		readOnly = append(readOnly, "-"+root+"/var/lib/dpkg")
	}
	if s.Check {
		readOnly = append(readOnly, dashed(s.DataDirs)...)
		if s.ConfigDir != "" {
			readOnly = append(readOnly, "-"+s.ConfigDir)
		}
		readOnly = append(readOnly, s.Reads...)
	}
	// what the /var/lib and /var/backups tmpfs does not cover (credential key, web and abox state, final backups)
	hidden := dashed([]string{s.P.Credstore, root + "/etc/credstore", root + "/etc/shadow", root + "/etc/gshadow",
		root + "/etc/ssh", root + "/etc/sudoers", root + "/etc/sudoers.d"})
	covered, bare := s.shownHomes()
	hidden = append(hidden, dashed(slices.DeleteFunc(slices.Clone(s.Host.Homes), func(h string) bool {
		return slices.Contains(covered, h) || slices.Contains(bare, h)
	}))...)
	emptied := s.emptied()
	for _, h := range bare {
		emptied = append(emptied, h+":ro")
	}
	return []sandboxSetting{
		{key: "CapabilityBoundingSet", values: SandboxCapabilities},
		{key: "TemporaryFileSystem", values: emptied},
		{key: "BindReadOnlyPaths", values: readOnly},
		{key: "BindPaths", values: binds},
		{key: "InaccessiblePaths", values: hidden},
	}
}

// emptied: the folders replaced with an empty read-only tmpfs: /run, abox's configuration, /var/lib, /var/backups, and
// abox's state and logs where outside those.
func (s Sandbox) emptied() []string {
	root := s.P.Root
	covered := []string{root + "/var/lib", root + "/var/backups"}
	out := []string{root + "/run:ro", s.P.Etc + ":ro"}
	for _, d := range covered {
		out = append(out, d+":ro")
	}
	for _, d := range []string{s.P.StateDir, s.P.LogDir} {
		if !slices.ContainsFunc(covered, func(c string) bool { return under(d, c) }) {
			out = append(out, d+":ro")
		}
	}
	return out
}

func under(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// SandboxProfile: the properties of a hook's or command check's transient unit.
func SandboxProfile(m *Manifest, s Sandbox) []string {
	limit := SandboxRuntimeMax
	if s.RuntimeMax > 0 {
		limit = s.RuntimeMax
	}
	return append(append(s.Account.lines(), s.lines(m, "", false, false, false)...), SandboxUMask, "RuntimeMaxSec="+strconv.Itoa(limit))
}

// CallSandbox: what a harness export's transient unit (SandboxCallProfile) hides and keeps: the box's paths, the trees
// the call reads (release and installed trees) and the homes hidden by name.
type CallSandbox struct {
	P     box.Paths
	Trees []string
	Homes []string
	// Network: a networked service's network, plus CallLoopback alone on the loopback, where the call's
	// private server listens; without it, a network of its own
	Network bool
	// Resolvers: the box's name servers (OpenResolvers), open with Network
	Resolvers []string
	// Deny: extra addresses denied with Network: the box's own, a public one included
	Deny []string
}

// CallLoopback: the one loopback address a networked call reaches (abox's services use 127.0.0.1), named in
// CallLoopbackEnv.
const (
	CallLoopback    = "127.0.0.2"
	CallLoopbackEnv = "ABOX_CALL_LOOPBACK"
)

// CallMemoryMax and CallTasksMax bound a harness export's unit.
const (
	CallMemoryMax = "2G"
	CallTasksMax  = "512"
)

// SandboxCallProfile: a harness export's transient unit (hostcall.Sandboxed), at least as strict as a hook's: a dynamic
// account, the hooks' flags and syscalls, ProtectSystem=strict, other processes invisible (ProtectProc=; PrivatePIDs=
// needs root), the same emptied folders with the trees bound back read-only, credstores, account files and homes
// hidden, its own network unless CallSandbox.Network, memory, tasks and runtimeMax bounded. Its PrivateTmp /tmp is the
// one writable place.
func SandboxCallProfile(runtimeMax int, s CallSandbox) []string {
	out := append([]string{"DynamicUser=yes"}, sandboxFlags...)
	out = append(out, "ProtectProc=invisible")
	out = append(out, SandboxSyscalls...)
	root := s.P.Root
	if s.P.Etc != "" {
		out = append(out, "TemporaryFileSystem="+strings.Join(Sandbox{P: s.P}.emptied(), " "))
	}
	var trees []string
	for _, t := range s.Trees {
		if t != "" && !slices.Contains(trees, t) {
			trees = append(trees, t)
		}
	}
	bound := dashed(trees)
	if s.Network {
		bound = append(bound, "-"+root+"/run/systemd/resolve") // where /etc/resolv.conf points
	}
	if len(bound) > 0 {
		out = append(out, "BindReadOnlyPaths="+strings.Join(bound, " "))
	}
	hidden := []string{root + "/etc/credstore", root + "/etc/shadow", root + "/etc/gshadow", root + "/etc/ssh",
		root + "/etc/sudoers", root + "/etc/sudoers.d"}
	if s.P.Credstore != "" {
		hidden = append([]string{s.P.Credstore}, hidden...)
	}
	for _, h := range s.Homes {
		if h != "" && !slices.Contains(hidden, h) {
			hidden = append(hidden, h)
		}
	}
	out = append(out, "InaccessiblePaths="+strings.Join(dashed(hidden), " "))
	if s.Network {
		out = append(out, addressFilter(s.Resolvers, s.Deny, []string{CallLoopback})...)
	} else {
		out = append(out, "PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6")
	}
	return append(out, "MemoryMax="+CallMemoryMax, "TasksMax="+CallTasksMax, SandboxUMask, "RuntimeMaxSec="+strconv.Itoa(runtimeMax))
}

// lines: the sandbox shared by a hook's transient unit and a generated service, one KEY=VALUE each (no resets: the unit
// is abox's own text). unit is the service's name ("" for a hook); credentials and own as in settings.
func (s Sandbox) lines(m *Manifest, unit string, network, credentials, own bool) []string {
	out := s.flags(own)
	credUnit := ""
	if credentials {
		credUnit = unit
	}
	for _, st := range s.settings(m, unit != "", credUnit, own) {
		if len(st.values) > 0 {
			out = append(out, st.key+"="+strings.Join(st.values, " "))
		}
	}
	switch {
	case network:
		out = append(out, addressFilter(s.Host.Resolvers, nil, nil)...)
	case unit != "":
		// a socket unit's fds come from the box's network: allow inet sockets in a network of its own
		out = append(out, "PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6")
	default:
		out = append(out, "PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX")
	}
	return out
}

// flags: PrivatePIDs= only for root: for another account it needs a user namespace the kernel refuses (NAMESPACE). A data
// hook that runs as the agents has the other accounts' processes hidden instead.
func (s Sandbox) flags(own bool) []string {
	out := append([]string(nil), sandboxFlags...)
	if covered, _ := s.shownHomes(); len(covered) > 0 {
		out[slices.Index(out, "ProtectHome=yes")] = "ProtectHome=tmpfs"
	}
	switch {
	case s.Account.User != "":
		out = append(out, "ProtectProc=invisible")
	case s.Host.PrivatePIDs && !own:
		out = append(out, "PrivatePIDs=yes")
	}
	return append(out, SandboxSyscalls...)
}

func dashed(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = "-" + p
	}
	return out
}

// SandboxOf: m's sandbox on this host, from m's manifest alone.
func SandboxOf(p box.Paths, m *Manifest, host SandboxHost) Sandbox {
	s := Sandbox{P: p, Tree: m.Dir,
		Docker: m.Capabilities != nil && m.Capabilities.Docker != nil, Host: host}
	for _, d := range m.RootDataDirs() {
		s.DataDirs = append(s.DataDirs, p.Root+d)
	}
	if IsHarness(m) {
		s.ConfigDir = HarnessConfigDir(p, m.ID)
	}
	return s
}

// HarnessConfigDir: the root-owned folder a harness's render writes and its service reads.
func HarnessConfigDir(p box.Paths, id string) string { return filepath.Join(p.Etc, id) }

// LoopbackResolvers: a resolv.conf's loopback nameservers the sandbox closes (all but systemd-resolved's stubs).
func LoopbackResolvers(resolvConf string) []string {
	var out []string
	for _, ns := range nameServers(resolvConf) {
		if ns.ip.IsLoopback() && !slices.Contains(SandboxStubs, ns.ip.String()) {
			out = append(out, ns.word)
		}
	}
	return out
}

// OpenResolvers: a resolv.conf's name servers that are systemd-resolved's stubs or in box.LANRanges's ranges, one
// address each, sorted (their order is no change of a unit). Another loopback or a link-local one stays closed:
// 169.254.169.254 is also a cloud's metadata service, and IPAddressAllow= takes no zone (fe80::1%eth0).
func OpenResolvers(resolvConf string) []string {
	var out []string
	for _, ns := range nameServers(resolvConf) {
		addr, err := netip.ParseAddr(ns.ip.String())
		if err == nil && (slices.Contains(SandboxStubs, addr.String()) || slices.ContainsFunc(box.LANRanges, func(p string) bool { return netip.MustParsePrefix(p).Contains(addr) })) {
			out = Add(out, addr.String())
		}
	}
	slices.Sort(out)
	return out
}

type nameServer struct {
	word string
	ip   net.IP
}

// nameServers: a resolv.conf's nameserver lines, the word as written and its address without its zone.
func nameServers(resolvConf string) []nameServer {
	var out []nameServer
	for _, line := range strings.Split(resolvConf, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		host, _, _ := strings.Cut(f[1], "%")
		if ip := net.ParseIP(host); ip != nil {
			out = append(out, nameServer{f[1], ip})
		}
	}
	return out
}
