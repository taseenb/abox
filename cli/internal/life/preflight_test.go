package life

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The preflight's branches that the install replay does not reach.

type preflightWorld struct {
	t         *testing.T
	run       *systest.FakeRunner
	p         box.Paths
	root, src string
	bin       string
	env       map[string]string
	passwd    map[string]string
	avail     int64 // KiB free, what df says
	listening string
	pf        *Preflight
	out       bytes.Buffer
	// what the fake commands answer (the fake runner takes the first matching rule, so a case changes these)
	machine               string
	systemdOut, distSays  string
	systemdExit, distExit int
	dfFails               bool
	noModule              bool // modprobe finds no nf_tables
}

var preflightTools = []string{"apt-get", "install", "getent", "useradd", "userdel", "loginctl", "systemd-creds", "openssl", "tar",
	"base64", "curl", "git", "jq", "rsync", "nft", "gh", "docker", "systemctl"}

func newPreflightWorld(t *testing.T) *preflightWorld {
	t.Helper()
	root := t.TempDir()
	w := &preflightWorld{t: t, run: &systest.FakeRunner{}, root: root, src: filepath.Join(root, "src"), bin: filepath.Join(root, "bin"),
		env: map[string]string{}, passwd: map[string]string{}, avail: 20 * 1024 * 1024}
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.p = p
	for _, tool := range preflightTools {
		w.write(filepath.Join(w.bin, tool), "", 0o755)
	}
	w.env["PATH"] = w.bin
	w.env["ABOX_OS_RELEASE"] = filepath.Join(root, "os-release")
	w.write(w.env["ABOX_OS_RELEASE"], "PRETTY_NAME=\"Debian GNU/Linux 12\"\nID=debian\nVERSION_ID=\"12\"\n", 0o644)
	w.write(filepath.Join(w.src, "VERSION"), "1.2.3-dev\n", 0o644)
	w.write(filepath.Join(w.src, "web", "dist", "index.html"), "<html>", 0o644)
	// the release build, and the test build the suites' world (Test) takes
	w.write(filepath.Join(w.src, "dist", "abox_1.2.3-dev_linux_amd64"), "", 0o755)
	w.write(filepath.Join(w.src, "dist", "abox-testhooks_1.2.3-dev_linux_amd64"), "", 0o755)
	// the release's extensions: their resources and port options make the disk and port lines
	catalog, err := filepath.Abs("../../../extensions")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(catalog, filepath.Join(w.src, "extensions")); err != nil {
		t.Fatal(err)
	}
	w.passwd["tester"] = "tester:x:1000:1000::" + root + "/home/tester:/bin/bash"

	w.machine, w.distSays = "x86_64", "abox 1.2.3-dev\n"
	w.systemdOut = "systemd 252 (252.39-1~deb12u1)\n+PAM +AUDIT\n"
	w.run.On("uname", "-m").Responds(func(sys.Cmd) sys.Result { return sys.Result{Stdout: []byte(w.machine + "\n")} })
	w.run.On("systemctl", "--version").Responds(func(sys.Cmd) sys.Result {
		return sys.Result{Stdout: []byte(w.systemdOut), ExitCode: w.systemdExit}
	})
	for _, name := range []string{"abox_1.2.3-dev_linux_amd64", "abox-testhooks_1.2.3-dev_linux_amd64"} {
		w.run.On(filepath.Join(w.src, "dist", name), "version").Responds(func(sys.Cmd) sys.Result {
			return sys.Result{Stdout: []byte(w.distSays), ExitCode: w.distExit}
		})
	}
	w.run.On("getent", "passwd").Responds(func(c sys.Cmd) sys.Result {
		if row, ok := w.passwd[c.Args[1]]; ok {
			return sys.Result{Stdout: []byte(row + "\n")}
		}
		return sys.Result{ExitCode: 2}
	})
	w.run.On("modprobe", "--dry-run", "--quiet", "nf_tables").Responds(func(sys.Cmd) sys.Result {
		if w.noModule {
			return sys.Result{ExitCode: 1}
		}
		return sys.Result{}
	})
	w.run.On("df", "-Pk").Responds(func(c sys.Cmd) sys.Result {
		if w.dfFails {
			return sys.Result{ExitCode: 1, Stderr: []byte("df: cannot read table of mounted file systems\n")}
		}
		return sys.Result{Stdout: []byte(fmt.Sprintf("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 41152736 100 %d 1%% /\n", w.avail))}
	})

	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: w.run, Getenv: func(k string) string { return w.env[k] },
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
	w.pf = &Preflight{Ctx: context.Background(), S: s, P: p, Test: true, Src: w.src, Admin: "tester", Exts: []string{"hindsight"},
		Harness: "opencode", Out: &w.out}
	return w
}

func (w *preflightWorld) write(path, text string, mode os.FileMode) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *preflightWorld) without(tools ...string) {
	for _, tool := range tools {
		if err := os.Remove(filepath.Join(w.bin, tool)); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *preflightWorld) check() (string, bool) {
	w.t.Helper()
	w.out.Reset()
	clitest.WriteSockets(w.t, w.root, w.listening) // the kernel's tables of the sandbox (no ss)
	ok := w.pf.Run()
	text := strings.ReplaceAll(w.out.String(), w.src, "<SRC>")
	return strings.ReplaceAll(text, w.root, "<ROOT>"), ok
}

func line(out, name string) string {
	for _, l := range strings.Split(out, "\n") {
		if len(l) > 9 && (strings.HasPrefix(l[9:], name+" — ") || l[9:] == name) {
			return l
		}
	}
	return ""
}

func TestPreflightOnAFreshHost(t *testing.T) {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		t.Log("(this host runs systemd; the systemd line is the same either way)")
	}
	w := newPreflightWorld(t)
	out, ok := w.check()
	want := `
== preflight (read-only)
  [ok]   privileges — root
  [ok]   admin account — tester, home <ROOT>/home/tester
  [ok]   distribution — debian 12
  [ok]   architecture — x86_64
  [ok]   abox binary — <SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64
  [ok]   systemd — systemd 252 (252.39-1~deb12u1)
  [ok]   apt — apt-get present
  [ok]   commands — host and credential tools present
  [ok]   runtime tools — curl, git, rsync and nftables already present
  [ok]   firewall — the kernel has nf_tables
  [plan] OpenCode — will install v2.4.1
  [plan] instance manifest — will create <ROOT>/etc/abox/instance.json
  [plan] service account — will create abox with marker abox-service-account
  [plan] agents account — will create abox-agent with marker abox-agent-account
  [plan] dev account — will create abox-dev with marker abox-dev-account
  [plan] web account — will create abox-web with marker abox-web-account
  [plan] deployed config — will create <ROOT>/etc/abox/config.json from the admin source
  [ok]   disk space — 20GiB free
  [plan] port 8888 — free. It will be published on loopback for Memory
  [plan] port 9999 — free. It will be published on loopback for Memory
  [ok]   code-host login — no code-host login in the service account's home

preflight: 12 ok, 9 planned, 0 warning(s), 0 failure(s)
`
	if !ok || out != want {
		t.Fatalf("ok=%v, output:\n%s\nwant:\n%s", ok, out, want)
	}
}

const validConfig = `{"schema_version":4,"admin_user":"tester","repos":[],"limits":{},"extensions":{}}`

func TestPreflightLines(t *testing.T) {
	for _, c := range []struct {
		name, check, want string
		setup             func(w *preflightWorld)
		fails             bool
	}{
		{name: "not root", check: "privileges", want: "  [fail] privileges — run with sudo", fails: true,
			setup: func(w *preflightWorld) { w.pf.Test = false }},
		{name: "root", check: "privileges", want: "  [ok]   privileges — root",
			setup: func(w *preflightWorld) {
				w.pf.Test, w.pf.Root = false, true
				w.write(filepath.Join(w.src, "cli", "go.mod"), "", 0o644)
			}},
		{name: "no admin", check: "admin account", want: "  [fail] admin account — pass --admin-user or run sudo from the admin account", fails: true,
			setup: func(w *preflightWorld) { w.pf.Admin = "" }},
		{name: "root admin", check: "admin account", want: "  [fail] admin account — pass --admin-user or run sudo from the admin account", fails: true,
			setup: func(w *preflightWorld) { w.pf.Admin = "root" }},
		{name: "unknown admin", check: "admin account", want: "  [fail] admin account — nobody2 does not exist", fails: true,
			setup: func(w *preflightWorld) { w.pf.Admin = "nobody2" }},
		{name: "admin without a home", check: "admin account", want: "  [fail] admin account — lp has no usable home directory", fails: true,
			setup: func(w *preflightWorld) { w.pf.Admin = "lp"; w.passwd["lp"] = "lp:x:7:7:lp:/:/usr/sbin/nologin" }},
		{name: "unsupported distribution", check: "distribution", want: "  [fail] distribution — ubuntu 22.04 is not supported (Ubuntu 24.04/26.04, Debian 12/13)", fails: true,
			setup: func(w *preflightWorld) { w.write(w.env["ABOX_OS_RELEASE"], "ID=ubuntu\nVERSION_ID=\"22.04\"\n", 0o644) }},
		{name: "no os-release", check: "distribution", want: "  [fail] distribution — cannot read <ROOT>/none. abox supports Ubuntu 24.04 and 26.04, and Debian 12 and 13", fails: true,
			setup: func(w *preflightWorld) { w.env["ABOX_OS_RELEASE"] = filepath.Join(w.root, "none") }},
		{name: "another machine", check: "architecture", want: "  [fail] architecture — riscv64 is not supported (x86_64 or aarch64)", fails: true,
			setup: func(w *preflightWorld) { w.machine = "riscv64" }},
		{name: "another machine's binary", check: "abox binary", want: "  [fail] abox binary — this machine is riscv64. The abox binary exists only for x86_64 and aarch64", fails: true,
			setup: func(w *preflightWorld) { w.machine = "riscv64" }},
		{name: "systemctl fails", check: "systemd", want: "  [ok]   systemd — present",
			setup: func(w *preflightWorld) { w.systemdOut, w.systemdExit = "", 1 }},
		{name: "systemctl fails after a line", check: "systemd", want: "  [ok]   systemd — systemd 252\npresent",
			setup: func(w *preflightWorld) { w.systemdOut, w.systemdExit = "systemd 252\nmore\n", 1 }},
		{name: "systemctl says nothing", check: "systemd", want: "  [ok]   systemd",
			setup: func(w *preflightWorld) { w.systemdOut = "" }},
		{name: "a control character from systemctl", check: "systemd", want: "  [ok]   systemd — systemd ?[31m252",
			setup: func(w *preflightWorld) { w.systemdOut = "systemd \x1b[31m252\n" }},
		{name: "no apt", check: "apt", want: "  [fail] apt — apt-based hosts only", fails: true,
			setup: func(w *preflightWorld) { w.without("apt-get") }},
		{name: "host tools missing", check: "commands", want: "  [fail] commands — missing: systemd-creds openssl base64", fails: true,
			setup: func(w *preflightWorld) { w.without("base64", "systemd-creds", "openssl") }},
		{name: "runtime tools missing", check: "runtime tools", want: "  [plan] runtime tools — will install: git rsync nftables",
			setup: func(w *preflightWorld) { w.without("docker", "git", "rsync", "nft") }},
		{name: "nf_tables as a module", check: "firewall", want: "  [ok]   firewall — the kernel has nf_tables",
			setup: func(w *preflightWorld) { w.noModule = false }},
		{name: "nf_tables loaded, no modprobe", check: "firewall", want: "  [ok]   firewall — the kernel has nf_tables",
			setup: func(w *preflightWorld) {
				w.noModule = true
				w.write(filepath.Join(w.root, "sys/module/nf_tables/refcnt"), "0\n", 0o644)
			}},
		{name: "no nf_tables", check: "firewall", want: "  [fail] firewall — the kernel has no nf_tables, which abox needs to keep the extensions off the local network. Use a kernel that has it", fails: true,
			setup: func(w *preflightWorld) { w.noModule = true }},
		{name: "OpenCode installed", check: "OpenCode", want: "  [ok]   OpenCode — v2.4.1 in <ROOT>/opt/abox/opencode",
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.root, "opt/abox/opencode/.abox-npm"), "@opencode/cli-linux-x64 2.4.1 sha512-X\nbin/opencode\n", 0o444)
				w.write(filepath.Join(w.root, "opt/abox/opencode/client", ".abox-npm"), "@opencode/client 2.4.1 sha512-X\nindex.js\n", 0o444)
			}},
		{name: "OpenCode to install", check: "OpenCode", want: "  [plan] OpenCode — will install v2.4.1", setup: func(*preflightWorld) {}},
		{name: "manifest without jq", check: "instance manifest", want: "  [fail] instance manifest — <ROOT>/etc/abox/instance.json is not a valid abox/instance@1 file", fails: true,
			setup: func(w *preflightWorld) { w.without("jq"); w.write(w.p.Instance, "{", 0o644) }},
		{name: "invalid manifest", check: "instance manifest", want: "  [fail] instance manifest — <ROOT>/etc/abox/instance.json is not a valid abox/instance@1 file", fails: true,
			setup: func(w *preflightWorld) { w.write(w.p.Instance, `{"schema":"something/else"}`, 0o644) }},
		{name: "a directory for the manifest", check: "instance manifest", want: "  [plan] instance manifest — will create <ROOT>/etc/abox/instance.json",
			setup: func(w *preflightWorld) { w.write(filepath.Join(w.p.Instance, "x"), "", 0o644) }},
		{name: "valid manifest", check: "instance manifest", want: "  [ok]   instance manifest — <ROOT>/etc/abox/instance.json (install 0b1c)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"install_id":"0b1c"}`, 0o644)
			}},
		{name: "manifest without an id", check: "instance manifest", want: "  [ok]   instance manifest — <ROOT>/etc/abox/instance.json (install ?)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1}`, 0o644)
			}},
		{name: "recorded account", check: "service account", want: "  [ok]   service account — abox (recorded, marker verified)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox"}}`, 0o644)
				w.passwd["abox"] = "abox:x:1001:1001:abox-service-account:" + w.root + "/home/abox:/usr/sbin/nologin"
			}},
		{name: "recorded account without its marker", check: "service account", want: "  [plan] service account — will create abox-2 with marker abox-service-account",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox"}}`, 0o644)
				w.passwd["abox"] = "abox:x:1001:1001:someone:" + w.root + "/home/abox:/usr/sbin/nologin"
			}},
		{name: "abox taken", check: "service account", want: "  [plan] service account — will create abox-2 with marker abox-service-account",
			setup: func(w *preflightWorld) { w.passwd["abox"] = "abox:x:1001:1001:someone:/home/abox:/bin/sh" }},
		{name: "every name taken", check: "service account", want: "  [fail] service account — no free name between abox and abox-99", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox"] = "abox:x:1001:1001::/home/abox:/bin/sh"
				for n := 2; n <= 99; n++ {
					w.passwd[fmt.Sprintf("abox-%d", n)] = "x:x:1:1::/:/bin/sh"
				}
			}},
		{name: "no agents' account", check: "agents account", want: "  [plan] agents account — will create abox-agent with marker abox-agent-account",
			setup: func(w *preflightWorld) {}},
		{name: "beside abox-2", check: "agents account", want: "  [plan] agents account — will create abox-2-agent with marker abox-agent-account",
			setup: func(w *preflightWorld) { w.passwd["abox"] = "abox:x:1001:1001:someone:/home/abox:/bin/sh" }},
		{name: "recorded agents' account", check: "agents account", want: "  [ok]   agents account — abox-agent (recorded, marker verified)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox"},"agent_account":{"name":"abox-agent"}}`, 0o644)
				w.passwd["abox"] = "abox:x:1001:1001:abox-service-account:" + w.root + "/home/abox:/usr/sbin/nologin"
				w.passwd["abox-agent"] = "abox-agent:x:1002:1002:abox-agent-account:" + w.root + "/home/abox-agent:/usr/sbin/nologin"
			}},
		{name: "an agents' account to adopt", check: "agents account", want: "  [ok]   agents account — abox-agent (marker verified)",
			setup: func(w *preflightWorld) {
				w.passwd["abox-agent"] = "abox-agent:x:1002:1002:abox-agent-account:" + w.root + "/home/abox-agent:/usr/sbin/nologin"
			}},
		{name: "abox-agent taken", check: "agents account", want: "  [fail] agents account — abox-agent exists but is not an abox agents' account, so the installer will not use it", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox-agent"] = "abox-agent:x:1002:1002:someone:/home/abox-agent:/bin/sh"
			}},
		{name: "the service account's marker is not the agents'", check: "agents account", want: "  [fail] agents account — abox-agent exists but is not an abox agents' account, so the installer will not use it", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox-agent"] = "abox-agent:x:1002:1002:abox-service-account:/home/abox-agent:/usr/sbin/nologin"
			}},
		{name: "every service name taken", check: "agents account", want: "", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox"] = "abox:x:1001:1001::/home/abox:/bin/sh"
				for n := 2; n <= 99; n++ {
					w.passwd[fmt.Sprintf("abox-%d", n)] = "x:x:1:1::/:/bin/sh"
				}
			}},
		{name: "no web account", check: "web account", want: "  [plan] web account — will create abox-web with marker abox-web-account",
			setup: func(w *preflightWorld) {}},
		{name: "web beside abox-2", check: "web account", want: "  [plan] web account — will create abox-2-web with marker abox-web-account",
			setup: func(w *preflightWorld) { w.passwd["abox"] = "abox:x:1001:1001:someone:/home/abox:/bin/sh" }},
		{name: "recorded web account", check: "web account", want: "  [ok]   web account — abox-web (recorded, marker verified)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox"},"web_account":{"name":"abox-web"}}`, 0o644)
				w.passwd["abox"] = "abox:x:1001:1001:abox-service-account:" + w.root + "/home/abox:/usr/sbin/nologin"
				w.passwd["abox-web"] = "abox-web:x:999:999:abox-web-account:/nonexistent:/usr/sbin/nologin"
			}},
		{name: "a web account to adopt", check: "web account", want: "  [ok]   web account — abox-web (marker verified)",
			setup: func(w *preflightWorld) {
				w.passwd["abox-web"] = "abox-web:x:999:999:abox-web-account:/nonexistent:/usr/sbin/nologin"
			}},
		{name: "abox-web taken", check: "web account", want: "  [fail] web account — abox-web exists but is not an abox web account, so the installer will not use it", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox-web"] = "abox-web:x:999:999:abox-agent-account:/nonexistent:/usr/sbin/nologin"
			}},
		{name: "no dev account", check: "dev account", want: "  [plan] dev account — will create abox-dev with marker abox-dev-account",
			setup: func(w *preflightWorld) {}},
		{name: "recorded dev account", check: "dev account", want: "  [ok]   dev account — abox-dev (recorded, marker verified)",
			setup: func(w *preflightWorld) {
				w.write(w.p.Instance, `{"schema":"abox/instance@1","schema_version":1,"account":{"name":"abox"},"dev_account":{"name":"abox-dev"}}`, 0o644)
				w.passwd["abox"] = "abox:x:1001:1001:abox-service-account:" + w.root + "/home/abox:/usr/sbin/nologin"
				w.passwd["abox-dev"] = "abox-dev:x:1003:1003:abox-dev-account:" + w.root + "/home/abox-dev:/usr/sbin/nologin"
			}},
		{name: "a dev account to adopt", check: "dev account", want: "  [ok]   dev account — abox-dev (marker verified)",
			setup: func(w *preflightWorld) {
				w.passwd["abox-dev"] = "abox-dev:x:1003:1003:abox-dev-account:" + w.root + "/home/abox-dev:/usr/sbin/nologin"
			}},
		{name: "abox-dev taken", check: "dev account", want: "  [fail] dev account — abox-dev exists but is not an abox person's account, so the installer will not use it", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox-dev"] = "abox-dev:x:1003:1003:abox-agent-account:/home/abox-dev:/bin/sh"
			}},
		{name: "a gh token in the agents' home", check: "code-host login", want: "  [fail] code-host login — <ROOT>/home/abox-agent/.config/gh/hosts.yml contains an OAuth token: the agents would hold a code-host credential, so install and upgrade are refused until it is removed: sudo -u abox-agent -H gh auth logout --hostname github.com", fails: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.root, "home", "abox-agent", ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_x\n", 0o600)
			}},
		{name: "a gh token in an existing agents' home", check: "code-host login", want: "  [fail] code-host login — <ROOT>/srv/agents/.config/gh/hosts.yml contains an OAuth token: the agents would hold a code-host credential, so install and upgrade are refused until it is removed: sudo -u abox-agent -H gh auth logout --hostname github.com", fails: true,
			setup: func(w *preflightWorld) {
				w.passwd["abox-agent"] = "abox-agent:x:1002:1002:abox-agent-account:" + w.root + "/srv/agents:/usr/sbin/nologin"
				w.write(filepath.Join(w.root, "srv", "agents", ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_x\n", 0o600)
			}},
		{name: "config without jq", check: "deployed config", want: "  [fail] deployed config — <ROOT>/etc/abox/config.json fails schema 4 validation: invalid JSON", fails: true,
			setup: func(w *preflightWorld) { w.without("jq"); w.write(w.p.ConfigDeployed, "{", 0o644) }},
		{name: "jq is not a runtime tool", check: "runtime tools", want: "  [ok]   runtime tools — curl, git, rsync and nftables already present",
			setup: func(w *preflightWorld) { w.without("jq") }},
		{name: "valid config", check: "deployed config", want: "  [ok]   deployed config — <ROOT>/etc/abox/config.json",
			setup: func(w *preflightWorld) {
				w.write(w.p.ConfigDeployed, validConfig, 0o644)
			}},
		{name: "a config of another schema", check: "deployed config", want: "  [fail] deployed config — <ROOT>/etc/abox/config.json fails schema 4 validation: schema_version: must be 4", fails: true,
			setup: func(w *preflightWorld) {
				w.write(w.p.ConfigDeployed, strings.Replace(validConfig, `"schema_version":4`, `"schema_version":3`, 1), 0o644)
			}},
		{name: "invalid config", check: "deployed config", want: "  [fail] deployed config — <ROOT>/etc/abox/config.json fails schema 4 validation: admin_user: must be a non-empty string (and 2 more)", fails: true,
			setup: func(w *preflightWorld) { w.write(w.p.ConfigDeployed, `{"schema_version":4,"repos":"x"}`, 0o644) }},
		{name: "a setting that this release does not have", check: "deployed config", want: "  [fail] deployed config — <ROOT>/etc/abox/config.json fails schema 4 validation: exposure: unknown key", fails: true,
			setup: func(w *preflightWorld) {
				w.write(w.p.ConfigDeployed, strings.Replace(validConfig, `"schema_version":4`, `"schema_version":4,"exposure":"lan"`, 1), 0o644)
			}},
		{name: "a config that is not an object", check: "deployed config", want: "  [fail] deployed config — <ROOT>/etc/abox/config.json fails schema 4 validation: config root must be an object", fails: true,
			setup: func(w *preflightWorld) { w.write(w.p.ConfigDeployed, `[1]`, 0o644) }},
		{name: "little disk", check: "disk space", want: "  [fail] disk space — 4.0GiB free under <ROOT>. The install needs at least 4GiB", fails: true,
			setup: func(w *preflightWorld) { w.avail = 4*1024*1024 - 1 }},
		{name: "some disk", check: "disk space", want: "  [warn] disk space — 4.0GiB free; Memory needs ~4GiB",
			setup: func(w *preflightWorld) { w.avail = 4 * 1024 * 1024 }},
		{name: "almost enough disk", check: "disk space", want: "  [warn] disk space — 16GiB free; Memory needs ~4GiB",
			setup: func(w *preflightWorld) { w.avail = 16*1024*1024 - 1 }},
		{name: "enough disk", check: "disk space", want: "  [ok]   disk space — 16GiB free",
			setup: func(w *preflightWorld) { w.avail = 16 * 1024 * 1024 }},
		{name: "no df", check: "disk space", want: "  [fail] disk space — 0B free under <ROOT>. The install needs at least 4GiB", fails: true,
			setup: func(w *preflightWorld) { w.dfFails = true }},
		{name: "port in use", check: "port 9999", want: "  [plan] port 9999 — in use. Free it before you enable Memory",
			setup: func(w *preflightWorld) { w.listening = "LISTEN 0 4096 127.0.0.1:9999 0.0.0.0:*\n" }},
		{name: "another port in use", check: "port 9999", want: "  [plan] port 9999 — free. It will be published on loopback for Memory",
			setup: func(w *preflightWorld) { w.listening = "LISTEN 0 4096 127.0.0.1:19999 0.0.0.0:*\n" }},
		{name: "the API's port in use", check: "port 8888", want: "  [plan] port 8888 — in use. Free it before you enable Memory",
			setup: func(w *preflightWorld) { w.listening = "LISTEN 0 4096 127.0.0.1:8888 0.0.0.0:*\n" }},
		{name: "configured port", check: "port 7777", want: "  [plan] port 7777 — in use. Free it before you enable Memory",
			setup: func(w *preflightWorld) {
				w.write(w.p.ConfigDeployed, strings.Replace(validConfig, `"extensions":{}`, `"extensions":{"docker":{},"hindsight":{"ports":{"ui":7777}}}`, 1), 0o644)
				w.listening = "LISTEN 0 4096 [::1]:7777 [::]:*\n"
			}},
		{name: "a gh token", check: "code-host login", want: "  [fail] code-host login — <ROOT>/home/abox/.config/gh/hosts.yml contains an OAuth token: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: sudo -u abox -H gh auth logout --hostname github.com", fails: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.p.Home, ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_x\n", 0o600)
			}},
		{name: "an empty token in a CRLF file", check: "code-host login", want: "  [ok]   code-host login — <ROOT>/home/abox/.config/gh/hosts.yml has no OAuth token",
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.p.Home, ".config", "gh", "hosts.yml"), "github.com:\r\n    oauth_token:\r\n    user: x\r\n", 0o600)
			}},
		{name: "a token in a CRLF file", check: "code-host login", want: "  [fail] code-host login — <ROOT>/home/abox/.config/gh/hosts.yml contains an OAuth token: a code-host credential in plain text beside the sealed one, so install and upgrade are refused until it is removed: sudo -u abox -H gh auth logout --hostname github.com", fails: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.p.Home, ".config", "gh", "hosts.yml"), "github.com:\r\n\voauth_token:\f'gho_x'\r\n", 0o600)
			}},
		{name: "a gh store that is too large", check: "code-host login", want: "  [fail] code-host login — <ROOT>/home/abox/.config/gh/hosts.yml cannot be checked (it is larger than 1 MiB); a code-host credential there would be plain text beside the sealed one, so install and upgrade are refused until it is removed", fails: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.p.Home, ".config", "gh", "hosts.yml"), strings.Repeat("# padding\n", 120000)+"oauth_token: gho_x\n", 0o600)
			}},
		{name: "a gh store root may not read", check: "code-host login", want: "  [warn] code-host login — <ROOT>/home/abox/.config/gh/hosts.yml is not readable. Check that it holds no credential",
			setup: func(w *preflightWorld) {
				if os.Geteuid() == 0 {
					w.t.Skip("root reads a 0000 file")
				}
				w.write(filepath.Join(w.p.Home, ".config", "gh", "hosts.yml"), "oauth_token: gho_x\n", 0o000)
			}},
		{name: "a gh store that is a link", check: "code-host login", want: "  [fail] code-host login — <ROOT>/home/abox/.config/gh/hosts.yml cannot be checked (it is a symbolic link); a code-host credential there would be plain text beside the sealed one, so install and upgrade are refused until it is removed", fails: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.root, "elsewhere"), "oauth_token: gho_x\n", 0o600)
				w.write(filepath.Join(w.p.Home, ".config", "gh", "x"), "", 0o600)
				if err := os.Symlink(filepath.Join(w.root, "elsewhere"), filepath.Join(w.p.Home, ".config", "gh", "hosts.yml")); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPreflightWorld(t)
			c.setup(w)
			out, ok := w.check()
			if strings.Contains(c.want, "\n") {
				// tty_safe keeps a newline: what systemctl printed, then "present", on two lines
				if !strings.Contains(out, "\n"+c.want+"\n") {
					t.Errorf("no %q in:\n%s", c.want, out)
				}
			} else if got := line(out, c.check); got != c.want {
				t.Errorf("%s line:\n got %q\nwant %q\n%s", c.check, got, c.want, out)
			}
			if ok == c.fails {
				t.Errorf("ok = %v, want %v\n%s", ok, !c.fails, out)
			}
			if !strings.Contains(out, "\npreflight: ") {
				t.Errorf("no summary:\n%s", out)
			}
		})
	}
}

// Without Memory: no ports, and 4GiB of disk is enough. Docker is never a preflight tool.
func TestPreflightWithoutExtensions(t *testing.T) {
	w := newPreflightWorld(t)
	w.pf.Exts = nil
	w.without("docker")
	w.avail = 4 * 1024 * 1024
	out, ok := w.check()
	if !ok {
		t.Fatalf("failed:\n%s", out)
	}
	for _, want := range []string{"  [ok]   runtime tools — curl, git, rsync and nftables already present\n", "  [ok]   disk space — 4.0GiB free\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "port 9999") || strings.Contains(out, "Memory") {
		t.Errorf("Memory's lines without Memory:\n%s", out)
	}
	w = newPreflightWorld(t)
	w.pf.Exts = []string{"docker"}
	w.without("docker")
	if out, _ := w.check(); !strings.Contains(out, "  [ok]   runtime tools — curl, git, rsync and nftables already present\n") || strings.Contains(out, "port 9999") {
		t.Errorf("--ext docker:\n%s", out)
	}
	for name, setup := range map[string]func(w *preflightWorld){
		"in the deployed configuration": func(w *preflightWorld) {
			w.write(w.p.ConfigDeployed, strings.Replace(validConfig, `"extensions":{}`, `"extensions":{"docker":{},"hindsight":{}}`, 1), 0o644)
		},
	} {
		w = newPreflightWorld(t)
		w.pf.Exts = nil
		w.without("docker")
		setup(w)
		if out, _ := w.check(); strings.Contains(out, "docker") || !strings.Contains(out, "port 9999") {
			t.Errorf("Memory %s:\n%s", name, out)
		}
	}
}

// Every wanted extension's disk adds to the 12 GiB abox wants; each one's ports are named.
func TestPreflightCountsEveryWantedExtension(t *testing.T) {
	w := newPreflightWorld(t)
	w.pf.Exts = []string{"hindsight", "big"}
	writeOutside(t, w.p, "big", map[string][]byte{"extension.json": []byte(`{"id": "big", "version": "1.0.0",
  "name": "Big", "description": "d", "resources": {"disk_gib": 10},
  "options": {"port": {"type": "number", "format": "port", "default": 18200, "description": "Its port."}}}`)})
	w.avail = 26*1024*1024 - 1
	out, _ := w.check()
	for _, want := range []string{"  [warn] disk space — 26GiB free; Memory and Big need ~14GiB\n",
		"  [plan] port 18200 — free. It will be published on loopback for Big\n", "  [plan] port 9999 — free. It will be published on loopback for Memory\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	w.avail = 26 * 1024 * 1024
	if out, _ := w.check(); !strings.Contains(out, "  [ok]   disk space — 26GiB free\n") {
		t.Errorf("enough for both:\n%s", out)
	}
}

func TestPreflightSummaryCountsEveryLine(t *testing.T) {
	w := newPreflightWorld(t)
	w.pf.Admin = ""
	w.without("apt-get", "docker")
	w.avail = 8 * 1024 * 1024
	out, ok := w.check()
	if ok || !strings.HasSuffix(out, "\npreflight: 9 ok, 9 planned, 1 warning(s), 2 failure(s)\n") {
		t.Fatalf("ok=%v\n%s", ok, out)
	}
}

func TestBinaryPlan(t *testing.T) {
	type goSays struct {
		version string
		fails   bool
	}
	for _, c := range []struct {
		name  string
		test  bool
		setup func(w *preflightWorld)
		goes  *goSays
		want  string
		ok    bool
	}{
		{name: "dist", test: true, want: "dist <SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64", ok: true},
		{name: "no VERSION", test: true, want: "there is no VERSION file in <SRC>",
			setup: func(w *preflightWorld) { w.write(filepath.Join(w.src, "VERSION"), " \n", 0o644) }},
		{name: "stale", test: true, want: "<SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64 is older than the Go sources under <SRC>/cli. Rebuild it with scripts/build.sh --testhooks, as tests/run.sh does",
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.src, "cli", "internal", "x.go"), "", 0o644)
				old := time.Now().Add(-time.Hour)
				if err := os.Chtimes(filepath.Join(w.src, "dist", "abox-testhooks_1.2.3-dev_linux_amd64"), old, old); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "test data newer than the binary", test: true, want: "dist <SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64", ok: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.src, "cli", "testdata", "golden", "x.txt"), "", 0o644)
				old := time.Now().Add(-time.Hour)
				if err := os.Chtimes(filepath.Join(w.src, "dist", "abox-testhooks_1.2.3-dev_linux_amd64"), old, old); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "stale only in a test", test: false, want: "dist <SRC>/dist/abox_1.2.3-dev_linux_amd64", ok: true,
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.src, "cli", "internal", "x.go"), "", 0o644)
				old := time.Now().Add(-time.Hour)
				if err := os.Chtimes(filepath.Join(w.src, "dist", "abox_1.2.3-dev_linux_amd64"), old, old); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "another release's binary", test: true, want: `<SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64 reports "abox 1.2.2" as its version, not "abox 1.2.3-dev". It is a binary of another release, or for another machine`,
			setup: func(w *preflightWorld) { w.distSays = "abox 1.2.2\n" }},
		{name: "a binary that says nothing", test: true, want: `<SRC>/dist/abox-testhooks_1.2.3-dev_linux_amd64 reports "nothing" as its version, not "abox 1.2.3-dev". It is a binary of another release, or for another machine`,
			setup: func(w *preflightWorld) { w.distSays, w.distExit = "", 126 }},
		{name: "a build", want: "build go1.25.1", ok: true, goes: &goSays{version: "go1.25.1\n"}},
		{name: "a development Go", want: "build go1.99", ok: true, goes: &goSays{version: "devel go1.99-abcdef Mon Jan 1\n"}},
		{name: "a build with the very Go of go.mod", want: "build go1.24.0", ok: true, goes: &goSays{version: "go1.24.0\n"}},
		{name: "a Go too old", goes: &goSays{version: "go1.23.4\n"},
			want: "there is no abox binary for linux/amd64 in <SRC>/dist (abox_1.2.3-dev_linux_amd64). The Go here (go1.23.4) cannot build one, because cli/go.mod needs go1.24.0 or newer. Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here"},
		{name: "a Go of a shorter version", goes: &goSays{version: "go1.24\n"},
			want: "there is no abox binary for linux/amd64 in <SRC>/dist (abox_1.2.3-dev_linux_amd64). The Go here (go1.24) cannot build one, because cli/go.mod needs go1.24.0 or newer. Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here"},
		{name: "a Go that fails", goes: &goSays{version: "go1.25.1\n", fails: true},
			want: "there is no abox binary for linux/amd64 in <SRC>/dist (abox_1.2.3-dev_linux_amd64). The Go here prints no version for go env GOVERSION, and cli/go.mod needs go1.24.0 or newer. Install from a release tree, build one with scripts/build.sh on a machine with that Go and copy its dist/ here, or install that Go here"},
		{name: "no Go", want: "there is no abox binary for linux/amd64 in <SRC>/dist (abox_1.2.3-dev_linux_amd64). Install from a release tree, or build one with scripts/build.sh on a machine with Go and copy its dist/ here",
			setup: func(w *preflightWorld) {
				w.write(filepath.Join(w.src, "cli", "go.mod"), "module x\n\ngo 1.24.0\n", 0o644)
			}},
		{name: "no build in a test", test: true, goes: &goSays{version: "go1.25.1\n"},
			want: "there is no abox binary for linux/amd64 in <SRC>/dist (abox-testhooks_1.2.3-dev_linux_amd64). Install from a release tree, or build one with scripts/build.sh on a machine with Go and copy its dist/ here"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newPreflightWorld(t)
			if c.goes != nil {
				for _, name := range []string{"abox_1.2.3-dev_linux_amd64", "abox-testhooks_1.2.3-dev_linux_amd64"} {
					if err := os.Remove(filepath.Join(w.src, "dist", name)); err != nil {
						t.Fatal(err)
					}
				}
				w.write(filepath.Join(w.src, "cli", "go.mod"), "module x\n\ngo 1.24.0\n", 0o644)
				w.write(filepath.Join(w.bin, "go"), "", 0o755)
				rule := w.run.On("go", "env", "GOVERSION").Prints(c.goes.version)
				if c.goes.fails {
					rule.Exits(1)
				}
			}
			if c.setup != nil {
				c.setup(w)
			}
			if c.name == "no Go" {
				_ = os.Remove(filepath.Join(w.src, "dist", "abox_1.2.3-dev_linux_amd64"))
			}
			got, ok := BinaryPlan(context.Background(), w.pf.S, w.src, c.test, "x86_64")
			got = strings.ReplaceAll(got, w.src, "<SRC>")
			if got != c.want || ok != c.ok {
				t.Fatalf("got %q, %v\nwant %q, %v", got, ok, c.want, c.ok)
			}
			for _, call := range w.run.Recorded() {
				if call.Cmd.Name == "go" && !slices.Contains(call.Cmd.Env, "GOTOOLCHAIN=local") {
					t.Errorf("the Go was asked without GOTOOLCHAIN=local: %s", call.Cmd.Describe())
				}
			}
		})
	}
}

// A box builds nothing: a source folder without the built web UI stops before anything changes, with the command.
func TestPreflightFailsWithoutABuiltWebUI(t *testing.T) {
	w := newPreflightWorld(t)
	if out, ok := w.check(); !ok || line(out, "web UI") != "" {
		t.Fatalf("a built one: ok=%v:\n%s", ok, out)
	}
	if err := os.Remove(filepath.Join(w.src, "web", "dist", "index.html")); err != nil {
		t.Fatal(err)
	}
	out, ok := w.check()
	if got := line(out, "web UI"); ok || !strings.Contains(got, "[fail]") || !strings.Contains(got, "Run bash scripts/build.sh in it first") {
		t.Fatalf("ok=%v, line %q:\n%s", ok, got, out)
	}
}

func TestVersionAtLeastIsSortV(t *testing.T) {
	// `printf '%s\n%s\n' NEED HAVE | sort -V | head -n 1` is NEED
	for _, c := range []struct {
		have, need string
		want       bool
	}{
		{"1.25.1", "1.24.0", true}, {"1.24.0", "1.24.0", true}, {"1.24", "1.24.0", false}, {"1.24.0", "1.24", true},
		{"1.23.10", "1.24.0", false}, {"1.100", "1.24", true}, {"2", "1.99.99", true}, {"1.9", "1.10", false},
	} {
		if got := versionAtLeast(c.have, c.need); got != c.want {
			t.Errorf("versionAtLeast(%q, %q) = %v, want %v", c.have, c.need, got, c.want)
		}
	}
}

// A drop-in that empties LoadCredential= fails the preflight; the same name masked in /etc does not.
func TestPreflightFailsWhenADropInTurnsOffCredentials(t *testing.T) {
	w := newPreflightWorld(t)
	w.write(filepath.Join(w.root, "run/systemd/system/service.d/zzz-lxc-service.conf"), "[Service]\nProtectHome=no\nLoadCredential=\nImportCredential=\n", 0o644)
	out, ok := w.check()
	if got := line(out, "systemd credentials"); ok || !strings.Contains(got, "[fail]") || !strings.Contains(got, "/run/systemd/system/service.d/zzz-lxc-service.conf turns off") {
		t.Fatalf("ok=%v, line %q:\n%s", ok, got, out)
	}
	w = newPreflightWorld(t)
	w.write(filepath.Join(w.root, "run/systemd/system/service.d/zzz-lxc-service.conf"), "[Service]\nLoadCredential=\n", 0o644)
	w.write(filepath.Join(w.root, "etc/systemd/system/service.d/zzz-lxc-service.conf"), "", 0o644)
	if out, ok := w.check(); !ok || line(out, "systemd credentials") != "" {
		t.Fatalf("hidden: ok=%v:\n%s", ok, out)
	}
}
