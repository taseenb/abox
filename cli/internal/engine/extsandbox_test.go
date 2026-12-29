package engine

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/backup"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// An extension's data hooks run sandboxed through systemd-run, and its service units carry the sandbox in their text.

func helloTree() map[string][]byte {
	return map[string][]byte{
		"extension.json": []byte(`{"id": "hello", "version": "1.0.0", "name": "Hello", "description": "d",
  "options": {"port": {"type": "number", "format": "port", "default": 8080, "description": "Its port."},
              "flag": {"type": "string", "default": "x", "description": "A word."}},
  "data": {"dirs": ["/var/lib/hello"], "backup": "data/backup", "restore": "data/restore"},
  "services": {"hello": {"run": ["/bin/hello", "--port", "{{options.port}}", "--flag", "{{options.flag}}"]},
    "tick": {"run": ["/bin/hello", "--tick"], "type": "oneshot"}}}`),
		"data/backup":  []byte("#!/bin/sh\n"),
		"data/restore": []byte("#!/bin/sh\n"),
	}
}

func (w *extWorld) addOutside(id string, files map[string][]byte) string {
	w.t.Helper()
	tree := writeOutside(w.t, w.p, id, files)
	if err := w.e.Load(); err != nil {
		w.t.Fatalf("%v\n%s", err, w.text())
	}
	if m := w.e.Cat[id]; m == nil || m.Origin != ext.OriginOutside {
		w.t.Fatalf("%s did not join the catalog as outside: %+v", id, m)
	}
	return tree
}

// withIcon gives files the icon every extension needs, when its manifest names none.
func withIcon(files map[string][]byte) {
	if m := string(files[ext.ManifestFile]); !strings.Contains(m, `"icon"`) {
		files[ext.ManifestFile] = []byte(strings.Replace(m, "{", `{"icon": "icon.png", `, 1))
		files["icon.png"] = ext.PlaceholderIcon()
	}
}

func writeOutside(t *testing.T, p box.Paths, id string, files map[string][]byte) string {
	t.Helper()
	withIcon(files)
	dir := filepath.Join(box.OutsideCatalog(p), id)
	tree := filepath.Join(dir, ext.OutsideTree)
	for rel, data := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "hooks/") || strings.HasPrefix(rel, "data/") {
			mode = 0o755
		}
		writeTestFile(t, filepath.Join(tree, rel), string(data), mode)
	}
	writeTestFile(t, filepath.Join(dir, ext.SourceFile), fmt.Sprintf(`{"v": 1, "kind": "dir", "location": "/src/%s",
  "digest": %q, "files": %d, "bytes": 1, "added_at": "2026-11-19T00:00:00Z", "added_by": "admin", "via": "cli"}`,
		id, ext.DigestFiles(files), len(files)), 0o600)
	return tree
}

func (w *extWorld) sandboxed(code *int) *[][]string {
	runs := &[][]string{}
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		*runs = append(*runs, c.Args)
		fillDump(c)
		return sys.Result{ExitCode: *code}
	})
	return runs
}

func fillDump(c sys.Cmd) {
	dir, backup := "", slices.ContainsFunc(c.Args, func(a string) bool { return strings.Contains(a, "abox-hook-") && strings.Contains(a, "_backup-") })
	for _, a := range c.Args {
		if i := strings.Index(a, ":"+ext.SandboxDump); i >= 0 && backup {
			f := strings.Fields(a[:i])
			dir = f[len(f)-1]
		}
	}
	if dir == "" && c.Name != "systemd-run" && strings.HasSuffix(c.Name, "backup") && len(c.Args) > 0 {
		dir = c.Args[len(c.Args)-1]
	}
	if dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "dump"), []byte("rows"), 0o600)
	}
}

func transient(t *testing.T, args []string) (unit string, props, env, exec []string) {
	t.Helper()
	if !slices.Equal(args[:4], []string{"--wait", "--pipe", "--collect", "--quiet"}) {
		t.Fatalf("not a waited transient unit: %q", args)
	}
	for i, a := range args[4:] {
		switch {
		case strings.HasPrefix(a, "--unit="):
			unit = strings.TrimPrefix(a, "--unit=")
		case strings.HasPrefix(a, "--uid="), strings.HasPrefix(a, "--gid="):
			t.Errorf("an outside hook runs as root, systemd-run's default: %q", a)
		case strings.HasPrefix(a, "--property="):
			props = append(props, strings.TrimPrefix(a, "--property="))
		case strings.HasPrefix(a, "--setenv="):
			env = append(env, strings.TrimPrefix(a, "--setenv="))
		default:
			return unit, props, env, args[4+i:]
		}
	}
	return unit, props, env, nil
}

// unwrapHooks answers sandboxed hooks as the box would: the fake runs the program the transient unit names, so a test's
// rules for the hook answer it. Registered before a test's own systemd-run rule.
func unwrapHooks(run *systest.FakeRunner, dir string) {
	inner := func(c sys.Cmd) (sys.Cmd, bool) {
		if c.Name != "systemd-run" || len(c.Args) < 4 {
			return sys.Cmd{}, false
		}
		out := sys.Cmd{Stdout: c.Stdout, Stderr: c.Stderr}
		var bound string
		for i, a := range c.Args[4:] {
			switch {
			case strings.HasPrefix(a, "--unit="), strings.HasPrefix(a, "--uid="), strings.HasPrefix(a, "--gid="):
			case strings.HasPrefix(a, "--property="):
				p := strings.TrimPrefix(a, "--property=")
				if v, ok := strings.CutPrefix(p, "RuntimeMaxSec="); ok {
					n, _ := strconv.Atoi(v)
					out.Timeout = time.Duration(n) * time.Second
				}
				if j := strings.Index(p, ":"+ext.SandboxDump); j >= 0 {
					f := strings.Fields(p[:j])
					bound = f[len(f)-1]
				}
			case strings.HasPrefix(a, "--setenv="):
				out.Env = append(out.Env, strings.TrimPrefix(a, "--setenv="))
			default:
				exec := slices.Clone(c.Args[4+i:])
				if !slices.ContainsFunc(exec, func(w string) bool { return strings.HasPrefix(w, dir+"/") }) {
					return sys.Cmd{}, false
				}
				if n := len(exec) - 1; bound != "" && exec[n] == ext.SandboxDump {
					exec[n] = bound
				}
				out.Name, out.Args = exec[0], exec[1:]
				return out, true
			}
		}
		return sys.Cmd{}, false
	}
	run.OnCmd(func(c sys.Cmd) bool { _, ok := inner(c); return ok }).Responds(func(c sys.Cmd) sys.Result {
		cmd, _ := inner(c)
		res, err := run.Run(context.Background(), cmd)
		if err != nil {
			return sys.Result{ExitCode: 127}
		}
		return res
	})
}

func (w *extWorld) host() ext.SandboxHost {
	w.t.Helper()
	in, err := box.ReadInstance([]byte(w.read(w.p.Instance)))
	if err != nil {
		w.t.Fatal(err)
	}
	h, err := w.e.host(in)
	if err != nil {
		w.t.Fatal(err)
	}
	if !slices.Contains(h.Homes, w.p.Home) {
		w.t.Errorf("the homes hidden by name: %q, want %s among them", h.Homes, w.p.Home)
	}
	return h
}

func prop(props []string, key string) string {
	for _, p := range props {
		if v, ok := strings.CutPrefix(p, key+"="); ok {
			return v
		}
	}
	return "<none>"
}

func TestAnOutsideHookRunsInItsSandbox(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	runs := w.sandboxed(&code)
	w.mustApply(w.desired(extTestConfig)) // another extension: none of its folders reaches hello's sandbox
	tree := w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"ext-test": {"greeting": "hi", "ports": {"api": 18080}}, "hello": {}}}`))
	m := w.e.Cat["hello"]
	dest := filepath.Join(w.root, "dump")
	if _, err := w.e.BackupData(m, dest); err != nil {
		t.Fatal(err)
	}

	if len(*runs) != 1 {
		t.Fatalf("systemd-run calls: %q", *runs)
	}
	unit, props, env, exec := transient(t, (*runs)[0])
	if want := fmt.Sprintf("abox-hook-hello_backup-%d-", os.Getpid()); !strings.HasPrefix(unit, want) {
		t.Errorf("unit %q, want %q…", unit, want)
	}
	s := ext.Sandbox{P: w.p, Tree: tree, DataDirs: []string{w.root + "/var/lib/hello"}, Dump: dest, Host: w.host()}
	if want := ext.SandboxProfile(m, s); !slices.Equal(props, want) || prop(props, "UMask") != "0077" {
		t.Errorf("properties:\n%s\nwant:\n%s", strings.Join(props, "\n"), strings.Join(want, "\n"))
	}
	// its data bound into the tmpfs on /var/lib, the dump beside it; ext-test's named nowhere
	if prop(props, "PrivateNetwork") != "yes" || prop(props, "BindPaths") != "-"+w.root+"/run/hello "+w.root+"/var/lib/hello "+dest+":"+ext.SandboxDump ||
		!strings.Contains(prop(props, "TemporaryFileSystem"), " "+w.root+"/var/lib:ro ") || strings.Contains(strings.Join(props, "\n"), "ext-test") {
		t.Errorf("properties: %q", props)
	}
	// ABOX_EXT_OPTIONS: a data hook's are the deployed configuration's, and this world has none
	if want := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "ABOX_EXT_ID=hello", "ABOX_EXT_DIR=" + tree,
		"ABOX_EXT_OPTIONS=null", "ABOX_HOOK=backup", "ABOX_AGENTS_USER=abox-agent", "ABOX_AGENTS_UID=1002",
		"ABOX_AGENTS_HOME=" + w.home, "ABOX_ARCH=" + runtime.GOARCH}; !slices.Equal(env, want) {
		t.Errorf("environment %q, want %q", env, want)
	}
	if !slices.Equal(exec, []string{filepath.Join(tree, "data/backup"), ext.SandboxDump}) {
		t.Errorf("program %q", exec)
	}
	if info, err := os.Stat(w.root + "/var/lib/hello"); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("its data dir: %v %v", info, err)
	}
	if inst := w.state()["hello"]; inst.Status != ext.StatusInstalled || inst.Origin != ext.OriginOutside {
		t.Errorf("record: %+v", inst)
	}
}

// A hook's systemd-run is waited for its sandbox's bound and a grace, so a stopped hook says it took longer.
func TestAnOutsideHookIsBoundByItsSandboxAndAGrace(t *testing.T) {
	w := newExtWorld(t)
	var timeouts []time.Duration
	w.run.On("systemd-run").Responds(func(c sys.Cmd) sys.Result {
		timeouts = append(timeouts, c.Timeout)
		return sys.Result{}
	})
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	if _, err := w.e.BackupData(w.e.Cat["hello"], filepath.Join(w.root, "dump")); err != nil {
		t.Fatal(err)
	}
	want := time.Duration(ext.SandboxRuntimeMax)*time.Second + CheckGrace
	if len(timeouts) == 0 || slices.ContainsFunc(timeouts, func(d time.Duration) bool { return d != want }) {
		t.Fatalf("the hooks' timeouts: %v, want %v", timeouts, want)
	}
}

func TestAnOutsideServiceIsWrittenWithItsSandboxAndStarted(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	tree := w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {"port": 9090}}}`))

	m := w.e.Cat["hello"]
	s := ext.Sandbox{P: w.p, Tree: tree, DataDirs: []string{w.root + "/var/lib/hello"}, Host: w.host()}
	in := ext.RenderInput{Values: ext.Values{Options: map[string]any{"port": 9090.0, "flag": "x"}, Home: w.home, UID: "1002"},
		Tree: w.p.Tree, Credstore: w.p.Credstore, Sandbox: &s}
	want, err := m.RenderAll(in)
	if err != nil {
		t.Fatal(err)
	}
	for u, text := range want {
		if got := w.read(filepath.Join(w.p.Systemd, u)); got != text {
			t.Errorf("%s:\n%s\nwant:\n%s", u, got, text)
		}
	}
	// /var/lib/hello is its state folder, which systemd mounts: not bound in
	if got := w.read(filepath.Join(w.p.Systemd, "abox-hello.service")); !strings.Contains(got, "\nExecStart=/bin/hello \"--port\" \"9090\" \"--flag\" \"x\"\n") ||
		!strings.Contains(got, "\nStateDirectory=hello\nStateDirectoryMode=0700\n") || strings.Contains(got, "\nBindPaths=") ||
		!strings.Contains(got, "\nDynamicUser=yes\n") {
		t.Errorf("the service:\n%s", got)
	}
	calls := w.run.Calls()
	if !slices.Contains(calls, "systemctl restart abox-hello.service") || !slices.Contains(calls, "systemctl enable abox-hello-tick.service") {
		t.Errorf("started: %q", calls)
	}
	if r := w.state()["hello"].All(); !slices.Equal(r.Units, []string{"abox-hello-tick.service", "abox-hello.service"}) {
		t.Errorf("record: %+v", r)
	}
	if in := w.state()["hello"].Inputs; !slices.Equal(slices.Sorted(maps.Keys(in)), []string{"abox-hello-tick.service", "abox-hello.service"}) {
		t.Errorf("the recorded inputs: %v", in)
	}

	before := len(w.run.Calls())
	w.mustApply(w.desired(`{"extensions": {"hello": {"port": 9091}}}`))
	if got := w.read(filepath.Join(w.p.Systemd, "abox-hello.service")); !strings.Contains(got, "\"--port\" \"9091\"") {
		t.Errorf("the service after the update:\n%s", got)
	}
	after := w.run.Calls()[before:]
	if !slices.Contains(after, "systemctl restart abox-hello.service") || slices.Contains(after, "systemctl restart abox-hello-tick.service") {
		t.Errorf("the update ran %q", after)
	}

	units := map[string]string{}
	for _, u := range []string{"abox-hello.service", "abox-hello-tick.service"} {
		units[u] = w.read(filepath.Join(w.p.Systemd, u))
	}
	both := `{"extensions": {"hello": {"port": 9091}, "ext-test": {"greeting": "hi", "ports": {"api": 18080}}}}`
	before = len(w.run.Calls())
	w.mustApply(w.desired(both))
	for u, text := range units {
		if got := w.read(filepath.Join(w.p.Systemd, u)); got != text {
			t.Errorf("%s after ext-test:\n%s", u, got)
		}
	}
	if after := w.run.Calls()[before:]; slices.ContainsFunc(after, func(c string) bool { return strings.Contains(c, "abox-hello") }) {
		t.Errorf("ext-test's add touched hello: %q", after)
	}
	before = len(w.run.Calls())
	w.mustApply(w.desired(both))
	if after := w.run.Calls()[before:]; len(after) != 0 {
		t.Errorf("a second apply ran %q", after)
	}
}

// A unit whose text is not abox's is rewritten by any apply; another extension's removal and purge leave it alone.
func TestAnEditedUnitIsRewrittenWithoutAChange(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.addOutside("hello", helloTree())
	both := `{"extensions": {"hello": {"port": 9090}, "ext-test": {"greeting": "hi", "ports": {"api": 18080}}}}`
	w.mustApply(w.desired(both))
	unit := filepath.Join(w.p.Systemd, "abox-hello.service")
	want := w.read(unit)
	writeTestFile(t, unit, "[Service]\nCapabilityBoundingSet=CAP_SETUID\n", 0o644)
	before := len(w.run.Calls())
	w.mustApply(w.desired(both))
	if got := w.read(unit); got != want {
		t.Errorf("an apply with no change left the unit:\n%s", got)
	}
	if after := w.run.Calls()[before:]; !slices.Contains(after, "systemctl try-restart abox-hello.service") {
		t.Errorf("not restarted: %q", after)
	}

	before = len(w.run.Calls())
	w.mustApply(w.desired(`{"extensions": {"hello": {"port": 9090}}}`)) // ext-test removed, its data kept
	writeTestFile(t, w.p.ConfigDeployed, `{"extensions": {"hello": {"port": 9090}}}`, 0o600)
	if err := w.e.Remove("ext-test", true); err != nil {
		t.Fatal(err)
	}
	if got := w.read(unit); got != want {
		t.Errorf("ext-test's removal and purge left the unit:\n%s", got)
	}
	if after := w.run.Calls()[before:]; slices.ContainsFunc(after, func(c string) bool { return strings.Contains(c, "abox-hello") }) {
		t.Errorf("ext-test's removal and purge touched hello: %q", after)
	}
}

// An option's value cannot change a generated unit's words: every word but the first is quoted.
func TestAnOptionCannotChangeTheWordsOfAUnit(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	w.sandboxed(&code)
	w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {"flag": "a\\b\" ExecStartPre=+/bin/sh $d%e"}}}`))
	if got := w.read(filepath.Join(w.p.Systemd, "abox-hello.service")); !strings.Contains(got, `"--flag" "a\\b\" ExecStartPre=+/bin/sh $$d%%e"`+"\n") {
		t.Errorf("the service:\n%s", got)
	}
}

func TestAnOutsideRemovalBacksUpSandboxed(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	runs := w.sandboxed(&code)
	tree := w.addOutside("hello", helloTree())
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	writeTestFile(t, filepath.Join(w.p.Systemd, "abox-hello-tick.service.d", "admin.conf"), "[Service]\n", 0o644)
	// its own account's RuntimeDirectory=, as systemd leaves it under RuntimeDirectoryPreserve=yes and DynamicUser=
	writeTestFile(t, filepath.Join(w.root, "run/private/hello/state"), "x", 0o600)
	if err := os.Symlink("private/hello", filepath.Join(w.root, "run/hello")); err != nil {
		t.Fatal(err)
	}
	w.mustApply(ext.Desired{})

	if len(*runs) != 1 {
		t.Fatalf("systemd-run calls: %q", *runs)
	}
	unit, props, _, exec := transient(t, (*runs)[0])
	finals := filepath.Join(w.root, "var/backups/abox/hello")
	if want := fmt.Sprintf("abox-hook-hello_backup-%d-", os.Getpid()); !strings.HasPrefix(unit, want) {
		t.Errorf("unit %q, want %q…", unit, want)
	}
	if bind := prop(props, "BindPaths"); bind != "-"+w.root+"/run/hello "+w.root+"/var/lib/hello "+finals+"/.staging-20260102T030405Z/ext/hello:"+ext.SandboxDump {
		t.Errorf("the dump is not bound: %q", bind)
	}
	if _, err := backup.Open(filepath.Join(finals, "final-20260102T030405Z.tar.gz")); err != nil {
		t.Errorf("the final archive: %v", err)
	}
	if !slices.Equal(exec, []string{filepath.Join(tree, "data/backup"), ext.SandboxDump}) {
		t.Errorf("backup program %q", exec)
	}
	if _, err := os.Stat(filepath.Join(w.root, "run/private/hello")); err == nil {
		t.Errorf("still there: %s", filepath.Join(w.root, "run/private/hello"))
	}
	if _, err := os.Lstat(filepath.Join(w.root, "run/hello")); err == nil {
		t.Errorf("/run/hello is still there: adding hello again would be refused")
	}
	if _, err := os.Stat(filepath.Join(w.p.Systemd, "abox-hello.service")); err == nil {
		t.Errorf("the unit is still there")
	}
	if _, err := os.Stat(filepath.Join(w.p.Systemd, "abox-hello-tick.service.d", "admin.conf")); err != nil {
		t.Errorf("the admin's drop-in: %v", err)
	}
}

// An outside Node hook's transient unit runs the box's Node on it, the dump after it for a backup.
func TestAnOutsideNodeHookRunsWithTheBoxsNode(t *testing.T) {
	w := newExtWorld(t)
	code := 0
	runs := w.sandboxed(&code)
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"data/backup"`, `"data/backup.mjs"`, 1))
	delete(files, "data/backup")
	files["data/backup.mjs"] = []byte("export {};\n")
	tree := w.addOutside("hello", files)
	w.mustApply(w.desired(`{"extensions": {"hello": {}}}`))
	w.mustApply(ext.Desired{})

	node := ext.NodeBin(w.p.Tree)
	if len(*runs) != 1 {
		t.Fatalf("systemd-run calls: %q", *runs)
	}
	if _, _, env, exec := transient(t, (*runs)[0]); !slices.Equal(exec, []string{node, filepath.Join(tree, "data/backup.mjs"), ext.SandboxDump}) ||
		!slices.Contains(env, "ABOX_HOOK=backup") {
		t.Errorf("backup: %q %q", exec, env)
	}
}

// A path a check reads goes into BindReadOnlyPaths=, which systemd splits on whitespace and whose ':' starts the bind's
// options: a path with either is refused before any copy, never a host path bound into the check.
func TestACheckReadsOnlyPlainPaths(t *testing.T) {
	w := newExtWorld(t)
	for _, r := range []string{"~/.cache/x /run/systemd/private", "~/a:b", "~/a\tb", "~/a\nb"} {
		if binds, _, err := w.e.checkReads([]string{r}); err == nil || !strings.Contains(err.Error(), "not a plain path") {
			t.Errorf("%q: %v, %v; want refused", r, binds, err)
		}
	}
	writeTestFile(t, filepath.Join(w.home, ".config/x.json"), "{}", 0o644)
	binds, done, err := w.e.checkReads([]string{"~/.config/x.json"})
	if err != nil || len(binds) != 1 || !strings.HasSuffix(binds[0], ":"+filepath.Join(w.home, ".config/x.json")) {
		t.Fatalf("a plain path: %v, %v", binds, err)
	}
	done()
}

// A doctor killed while its check ran leaves its copies: the next check removes a folder older than any check's bound,
// never a younger one (a check that runs now).
func TestTheNextCheckRemovesStaleCopies(t *testing.T) {
	w := newExtWorld(t)
	stale, fresh := filepath.Join(w.p.StateDir, ".check-reads-1"), filepath.Join(w.p.StateDir, ".check-reads-2")
	for _, d := range []string{stale, fresh} {
		writeTestFile(t, filepath.Join(d, "0"), "copied", 0o600)
	}
	old := w.e.S.Now().Add(-time.Duration(ext.ProbeTimeoutMax)*time.Second - CheckGrace - time.Minute)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	_, done, err := w.e.checkReads([]string{"~/.config/none.json"})
	if err != nil {
		t.Fatal(err)
	}
	done()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale copies stay: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a running check's copies are gone: %v", err)
	}
}

// An outside tree stored with its author's tooling (a tsconfig.json, test/, a contract's fake) has every file in its
// digest. The box's digest of that tree is its record: no update is planned, an op is not refused, and the doctor's
// source digest is the record.
func TestAnOutsideTreeStoredWithItsToolingKeepsItsDigest(t *testing.T) {
	w := newExtWorld(t)
	files := helloTree()
	for _, rel := range []string{"tsconfig.json", "test/hello.test.ts", "contracts/repo-host@1/fake.ts"} {
		files[rel] = []byte("tooling\n")
	}
	w.addOutside("hello", files) // its source.json's digest is of every file
	desired := w.desired(`{"extensions": {"hello": {}}}`)
	w.mustApply(desired)
	old := ext.DigestFiles(files)
	if err := w.e.B.Record(func(in *box.Instance) error {
		return w.e.edit(in, "hello", func(inst *ext.Installed) { inst.Digest = old })
	}); err != nil {
		t.Fatal(err)
	}
	w.e.digests = nil
	if d, err := w.e.digest("hello"); err != nil || d != old {
		t.Fatalf("the box's digest of the stored tree is %s (%v), its record %s: an op would be refused", d, err, old)
	}
	changes, err := w.e.Plan(desired)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.ID == "hello" {
			t.Errorf("a change planned for the unchanged tree: %+v", c)
		}
	}
	if inst := w.state()["hello"]; inst.Digest != old {
		t.Errorf("record %s, the source's (the doctor's) %s", inst.Digest, old)
	}
}
