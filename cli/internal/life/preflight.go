package life

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The installer's read-only preflight: every prerequisite and host policy checked before anything changes.

type Preflight struct {
	Ctx        context.Context
	S          sys.Session
	P          box.Paths
	Root, Test bool
	Src        string
	Admin      string
	// Exts: an extension's lines are planned only when it is wanted.
	Exts []string
	// Harness: the harness the install lays down ("" none), whose packages it plans
	Harness string
	Out     io.Writer
	// Systemd: the version systemctl --version printed (nil: it did not answer, or not as systemd)
	Systemd *int

	ok, warn, plan, fail int
	// flagged: the warning and failing rows, in order
	flagged []preflightRow
}

// preflightRow is a row of the preflight: its status (ok, warn, plan, fail), the check's name and what it found.
type preflightRow struct{ status, name, detail string }

// said is the row as a line says it: "name: detail".
func (r preflightRow) said() string {
	if r.detail == "" {
		return r.name
	}
	return r.name + ": " + r.detail
}

func (p *Preflight) line(status, name, detail string) {
	switch status {
	case "ok":
		p.ok++
	case "warn":
		p.warn++
	case "plan":
		p.plan++
	case "fail":
		p.fail++
	}
	mark := map[string]string{"ok": "[ok]  ", "warn": "[warn]", "plan": "[plan]", "fail": "[fail]"}[status]
	// a detail can be what a program printed (systemctl's version): made safe for the terminal
	name, detail = render.Safe(name), render.Safe(detail)
	if status == "warn" || status == "fail" {
		p.flagged = append(p.flagged, preflightRow{status, name, detail})
	}
	if detail != "" {
		detail = " — " + detail
	}
	fmt.Fprintf(p.Out, "  %s %s%s\n", mark, name, detail)
}

func (p *Preflight) has(name string) bool {
	_, err := sys.LookPath(name, p.S.Getenv("PATH"))
	return err == nil
}

func (p *Preflight) firstLine(name string, args ...string) (string, bool) {
	return firstLine(p.Ctx, p.S, sys.Cmd{Name: name, Args: args})
}

func firstLine(ctx context.Context, s sys.Session, c sys.Cmd) (string, bool) {
	res, err := s.Runner.Run(ctx, c)
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(string(res.Stdout), "\n")
	return line, res.OK()
}

func (p *Preflight) isDir(path string) bool  { return dirIn(p.S.FS, path) }
func (p *Preflight) isFile(path string) bool { return fileIn(p.S.FS, path) }

func dirIn(files sys.FS, path string) bool {
	info, err := files.Stat(path)
	return err == nil && info.IsDir()
}

func fileIn(files sys.FS, path string) bool {
	info, err := files.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Run writes the preflight's rows and count on Out (its banner in Out's details) and reports whether none failed.
func (p *Preflight) Run() bool {
	fmt.Fprintf(sys.DetailsOf(p.Out), "\n== preflight (read-only)\n")

	if p.Test || p.Root {
		p.line("ok", "privileges", "root")
	} else {
		p.line("fail", "privileges", "run with sudo")
	}

	p.checkAdmin()

	id, version := sys.Distro(p.S.FS, sys.OSReleasePath(p.S.Getenv))
	switch {
	case sys.DistroSupported(id, version):
		p.line("ok", "distribution", id+" "+version)
	case id == "unknown" || version == "unknown":
		p.line("fail", "distribution", "cannot read "+sys.OSReleasePath(p.S.Getenv)+". abox supports Ubuntu 24.04 and 26.04, and Debian 12 and 13")
	default:
		p.line("fail", "distribution", id+" "+version+" is not supported (Ubuntu 24.04/26.04, Debian 12/13)")
	}

	machine, _ := p.firstLine("uname", "-m")
	if sys.ArchSupported(machine) {
		p.line("ok", "architecture", machine)
	} else {
		p.line("fail", "architecture", machine+" is not supported (x86_64 or aarch64)")
	}

	if plan, ok := BinaryPlan(p.Ctx, p.S, p.Src, p.Test, machine); !ok {
		p.line("fail", "abox binary", plan)
	} else if dist, isDist := strings.CutPrefix(plan, "dist "); isDist {
		p.line("ok", "abox binary", dist)
	} else if built := p.S.Getenv("ABOX_BINARY_BUILT"); built != "" {
		p.line("ok", "abox binary", built+" (built here with "+strings.TrimPrefix(plan, "build ")+")")
	} else {
		p.line("plan", "abox binary", "will be built here with "+strings.TrimPrefix(plan, "build "))
	}
	p.checkWebUI()

	if p.isDir("/run/systemd/system") || p.has("systemctl") {
		version, ok := p.firstLine("systemctl", "--version")
		if ok {
			if v := sys.SystemdVersionOf(version); v > 0 { // 0: not read, so the sandbox asks again (and fails closed)
				p.Systemd = &v
			}
		} else {
			version = strings.TrimPrefix(version+"\npresent", "\n")
		}
		p.line("ok", "systemd", version)
		p.checkCredentials()
	} else {
		p.line("fail", "systemd", "systemd is required")
	}

	if p.has("apt-get") {
		p.line("ok", "apt", "apt-get present")
	} else {
		p.line("fail", "apt", "apt-based hosts only")
	}

	var missing []string
	for _, cmd := range sys.HostCommands {
		if !p.has(cmd) {
			missing = append(missing, cmd)
		}
	}
	if len(missing) == 0 {
		p.line("ok", "commands", "host and credential tools present")
	} else {
		p.line("fail", "commands", "missing: "+strings.Join(missing, " "))
	}

	var later []string
	for _, tool := range []struct{ cmd, pkg string }{{"curl", "curl"}, {"git", "git"}, {"rsync", "rsync"}, {"nft", "nftables"}} {
		if !p.has(tool.cmd) {
			later = append(later, tool.pkg)
		}
	}
	if len(later) == 0 {
		p.line("ok", "runtime tools", "curl, git, rsync and nftables already present")
	} else {
		p.line("plan", "runtime tools", "will install: "+strings.Join(later, " "))
	}
	p.checkFirewallSupport()
	p.harnessPackages()

	switch {
	case !p.isFile(p.P.Instance):
		p.line("plan", "instance manifest", "will create "+p.P.Instance)
	default:
		if in := box.ValidInstance(p.S.FS, p.P.Instance); in != nil {
			p.line("ok", "instance manifest", p.P.Instance+" (install "+cmp.Or(in.InstallID, "?")+")")
		} else {
			p.line("fail", "instance manifest", p.P.Instance+" is not a valid abox/instance@1 file")
		}
	}

	acct := &Account{Ctx: p.Ctx, S: p.S, P: p.P, Test: p.Test}
	service := ""
	if recorded := acct.recorded(); recorded != "" && acct.markerOK(recorded) {
		p.line("ok", "service account", recorded+" (recorded, marker verified)")
		service = recorded
	} else if candidate := acct.Pick(); candidate != "" {
		p.line("plan", "service account", "will create "+candidate+" with marker "+p.P.Marker)
		service = candidate
	} else {
		p.line("fail", "service account", "no free name between abox and abox-99")
	}
	agents := p.checkAgentsAccount(acct, service)
	p.checkDevAccount(service)
	p.checkWebAccount(service)

	p.checkDeployedConfig()
	wanted := p.wanted()
	p.checkDisk(wanted)
	for _, w := range wanted {
		for _, pv := range ext.PortValues(w.m, w.options) {
			port := strconv.Itoa(pv.Port)
			if sys.PortInUse(p.S.FS, p.P.Root, port) {
				p.line("plan", "port "+port, "in use. Free it before you enable "+w.m.Name)
			} else {
				p.line("plan", "port "+port, "free. It will be published on loopback for "+w.m.Name)
			}
		}
	}

	status, detail := apply.CodeHostLoginPolicy(p.S.FS, p.P, agents)
	p.line(status, "code-host login", detail)

	fmt.Fprintf(p.Out, "\npreflight: %d ok, %d planned, %d warning(s), %d failure(s)\n", p.ok, p.plan, p.warn, p.fail)
	return p.fail == 0
}

// checkAgentsAccount: an existing account of the agents' name without the marker is a failure (never adopted).
func (p *Preflight) checkAgentsAccount(svc *Account, service string) box.AgentAccount {
	sp := p.P
	if service != "" {
		sp.User = service
	}
	view := NewAgentsAccount(&Account{Ctx: p.Ctx, S: p.S, P: sp, Test: p.Test})
	name := view.Name()
	lookup := func(n string) (box.Account, bool) { return sys.LookupAccount(p.Ctx, p.S.Runner, n) }
	agents := box.AgentAccountNamed(sp, name, p.S.Getenv, lookup)
	switch {
	case service == "":
	case !view.exists(name):
		p.line("plan", "agents account", "will create "+name+" with marker "+box.AgentMarker)
	case !view.markerOK(name):
		p.line("fail", "agents account", name+" exists but is not an abox agents' account, so the installer will not use it")
	case view.recordedAgents() == name:
		p.line("ok", "agents account", name+" (recorded, marker verified)")
	default:
		p.line("ok", "agents account", name+" (marker verified)")
	}
	return agents
}

func (p *Preflight) checkWebAccount(service string) {
	if service == "" {
		return
	}
	sp := p.P
	sp.User = service
	view := NewWebAccount(&Account{Ctx: p.Ctx, S: p.S, P: sp, Test: p.Test})
	name := view.Name()
	switch {
	case !view.exists(name):
		p.line("plan", "web account", "will create "+name+" with marker "+box.WebMarker)
	case !view.markerOK(name):
		p.line("fail", "web account", name+" exists but is not an abox web account, so the installer will not use it")
	case view.recordedWeb() == name:
		p.line("ok", "web account", name+" (recorded, marker verified)")
	default:
		p.line("ok", "web account", name+" (marker verified)")
	}
}

func joinAnd(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func (p *Preflight) checkAdmin() {
	admin := p.Admin
	if admin == "" || admin == "root" {
		p.line("fail", "admin account", "pass --admin-user or run sudo from the admin account")
		return
	}
	e, ok := sys.LookupPasswd(p.Ctx, p.S.Runner, admin)
	if !ok {
		p.line("fail", "admin account", admin+" does not exist")
		return
	}
	if e.Home == "/" || e.Home == "" {
		p.line("fail", "admin account", admin+" has no usable home directory")
		return
	}
	p.line("ok", "admin account", admin+", home "+e.Home)
}

func (p *Preflight) checkDeployedConfig() {
	file := p.P.ConfigDeployed
	_, problems := apply.CheckConfigFile(p.S.FS, file)
	switch {
	case !p.isFile(file):
		p.line("plan", "deployed config", "will create "+file+" from the admin source")
	case problems == nil:
		p.line("ok", "deployed config", file)
	default:
		p.line("fail", "deployed config", box.ConfigFault(file, problems))
	}
}

type wantedExt struct {
	m       *ext.Manifest
	options map[string]any
}

// wanted: the release's extensions the install lays down, each after what it requires.
func (p *Preflight) wanted() []wantedExt {
	cat, _ := apply.Catalog(p.S.FS, p.Src, p.P)
	cfg := apply.ReadConfig(p.S.FS, p.P.ConfigDeployed)
	ids := slices.Clone(p.Exts)
	for _, e := range cfg.Extensions {
		ids = append(ids, e.ID)
	}
	var order []string
	var add func(id string)
	add = func(id string) {
		if m := cat[id]; m != nil && !slices.Contains(order, id) {
			for _, r := range m.Requires {
				add(r)
			}
			order = append(order, id)
		}
	}
	for _, id := range ids {
		add(id)
	}
	desired, _ := ext.DesiredOf(cat, cfg)
	var out []wantedExt
	for _, id := range order {
		options, ok := desired[id]
		if !ok {
			options, _ = ext.Resolve(cat[id].Options, nil, "extensions."+id)
		}
		out = append(out, wantedExt{m: cat[id], options: options})
	}
	return out
}

// DiskBase is the free disk (GiB) abox wants beyond the 4 required; the warning adds the wanted extensions' disk.
const DiskBase = 12

func (p *Preflight) checkDisk(wanted []wantedExt) {
	probe := filepath.Dir(p.P.Tree)
	for !p.isDir(probe) && probe != "/" {
		probe = filepath.Dir(probe)
	}
	var avail int64
	if res, err := p.S.Runner.Run(p.Ctx, sys.Cmd{Name: "df", Args: []string{"-Pk", probe}}); err == nil {
		lines := strings.Split(string(res.Stdout), "\n")
		if len(lines) > 1 {
			if fields := strings.Fields(lines[1]); len(fields) > 3 {
				avail, _ = strconv.ParseInt(fields[3], 10, 64)
			}
		}
	}
	need, names := 0, []string{}
	for _, w := range wanted {
		if n := w.m.DiskGiB(); n > 0 {
			need += n
			names = append(names, w.m.Name)
		}
	}
	needs := " needs"
	if len(names) > 1 {
		needs = " need"
	}
	free := render.Bytes(avail * 1024)
	switch {
	case avail < 4*1024*1024:
		p.line("fail", "disk space", free+" free under "+probe+". The install needs at least 4GiB")
	case need > 0 && avail < int64(DiskBase+need)*1024*1024:
		p.line("warn", "disk space", fmt.Sprintf("%s free; %s%s ~%dGiB", free, joinAnd(names), needs, need))
	default:
		p.line("ok", "disk space", free+" free")
	}
}

func BinaryArch(machine string) string {
	switch machine {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return ""
}

var goVersionWord = regexp.MustCompile(`go([0-9]+(\.[0-9]+)*)`)

func BinaryPlan(ctx context.Context, s sys.Session, src string, test bool, machine string) (string, bool) {
	arch := BinaryArch(machine)
	if arch == "" {
		return "this machine is " + machine + ". The abox binary exists only for x86_64 and aarch64", false
	}
	raw, _ := s.FS.ReadFile(filepath.Join(src, "VERSION"))
	version := strings.Join(strings.Fields(string(raw)), "")
	if version == "" {
		return "there is no VERSION file in " + src, false
	}
	// the suites' world (test) runs the test build, scripts/build.sh --testhooks; a release tree has none
	name := "abox_" + version + "_linux_" + arch
	if test {
		name = "abox-testhooks_" + version + "_linux_" + arch
	}
	dist := filepath.Join(src, "dist", name)
	if info, err := s.FS.Stat(dist); err == nil && info.Mode().IsRegular() {
		if test && dirIn(s.FS, filepath.Join(src, "cli")) && stale(s.FS, src, info.ModTime().UnixNano()) {
			return dist + " is older than the Go sources under " + src + "/cli. Rebuild it with scripts/build.sh --testhooks, as tests/run.sh does", false
		}
		says, _ := firstLine(ctx, s, sys.Cmd{Name: dist, Args: []string{"version"}})
		if says != "abox "+version {
			shown := says
			if shown == "" {
				shown = "nothing"
			}
			return dist + ` reports "` + shown + `" as its version, not "abox ` + version + `". It is a binary of another release, or for another machine`, false
		}
		return "dist " + dist, true
	}
	if !test && fileIn(s.FS, filepath.Join(src, "cli", "go.mod")) {
		if _, err := sys.LookPath("go", s.Getenv("PATH")); err == nil {
			have := ""
			res, err := s.Runner.Run(ctx, sys.Cmd{Name: "go", Args: []string{"env", "GOVERSION"}, Env: []string{"GOTOOLCHAIN=local"}})
			if err == nil && res.OK() {
				if m := goVersionWord.FindStringSubmatch(string(res.Stdout)); m != nil {
					have = m[1]
				}
			}
			need := goModLine(s.FS, filepath.Join(src, "cli", "go.mod"))
			if have != "" && (need == "" || versionAtLeast(have, need)) {
				return "build go" + have, true
			}
			why := "The Go here prints no version for go env GOVERSION, and cli/go.mod needs go" + orQ(need) + " or newer"
			if have != "" {
				why = "The Go here (go" + have + ") cannot build one, because cli/go.mod needs go" + need + " or newer"
			}
			return "there is no abox binary for linux/" + arch + " in " + src + "/dist (" + name + "). " + why +
				". Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here", false
		}
	}
	return "there is no abox binary for linux/" + arch + " in " + src + "/dist (" + name +
		"). Install from a release tree, or build one with scripts/build.sh on a machine with Go and copy its dist/ here", false
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func stale(files sys.FS, src string, mod int64) bool {
	found := false
	_ = files.Walk(filepath.Join(src, "cli"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir // test data never goes into the binary
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil && info.ModTime().UnixNano() > mod {
				found = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}

func goModLine(files sys.FS, path string) string {
	data, err := files.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "go" {
			return f[1]
		}
	}
	return ""
}

// versionAtLeast compares dotted versions as `sort -V` does (1.24 before 1.24.0).
func versionAtLeast(have, need string) bool {
	h, n := strings.Split(have, "."), strings.Split(need, ".")
	for i := 0; i < len(h) && i < len(n); i++ {
		a, _ := strconv.Atoi(h[i])
		b, _ := strconv.Atoi(n[i])
		if a != b {
			return a > b
		}
	}
	return len(h) >= len(n)
}

// serviceDropIns: every service's drop-in folders, in systemd's precedence.
var serviceDropIns = []string{"/etc/systemd/system/service.d", "/run/systemd/system/service.d", "/usr/lib/systemd/system/service.d",
	"/lib/systemd/system/service.d"}

var resetsCredentials = regexp.MustCompile(`(?m)^[ \t]*(LoadCredential|LoadCredentialEncrypted)=[ \t]*$`)

// checkCredentials: a drop-in for every service that empties LoadCredential= (an LXC container's defaults) leaves no
// abox service its sealed keys: a failure, named with its file.
func (p *Preflight) checkCredentials() {
	seen := map[string]bool{}
	for _, dir := range serviceDropIns {
		entries, _ := p.S.FS.ReadDir(p.P.Root + dir)
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".conf") || seen[e.Name()] {
				continue
			}
			seen[e.Name()] = true
			path := dir + "/" + e.Name()
			if text, err := p.S.FS.ReadFileLimit(p.P.Root+path, 64<<10); err == nil && resetsCredentials.Match(text) {
				p.line("fail", "systemd credentials", path+" turns off every service's credentials (LoadCredential=); "+
					"abox's services read their keys from them: hide it with a link to /dev/null at /etc/systemd/system/service.d/"+
					e.Name()+" if this host allows it")
				return
			}
		}
	}
}
