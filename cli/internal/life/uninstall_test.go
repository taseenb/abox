package life

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/engine"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func pathsAt(t *testing.T, root string) box.Paths {
	t.Helper()
	p, err := box.PathsFromEnv(func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRemovableIsTheAllowList(t *testing.T) {
	root := t.TempDir()
	p := pathsAt(t, root)
	s := sys.Session{FS: sys.OSFS{NoSync: true}}
	if err := os.MkdirAll(p.LocalBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.Bin+"/dev-up", p.LocalBin+"/dev-up"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", p.LocalBin+"/evil"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.LocalBin+"/plain", nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		p.Tree: true, p.Tree + "/lib": true, p.Etc: true, p.LogDir + "/x": true, p.StateDir: true, p.Home + "/workspace": true,
		p.Credstore + "/abox-github-token.cred": true, p.Systemd + "/abox-web.service": true,
		p.LocalBin + "/abox": true, p.ComposePlugin: true, p.LocalBin + "/dev-up": true, "/home/admin/.abox/config.json": true,
		p.Systemd + "/" + box.ExtSliceUnit: true, p.Systemd + "/system-other.slice": false,
		p.Credstore: false, p.Systemd + "/ssh.service": false, p.LocalBin + "/evil": false, p.LocalBin + "/plain": false,
		"/etc/passwd": false, "/": false, "": false, "relative/x": false, p.Tree + "/../../etc": false, "/home/admin/.ssh": false,
		p.Tree + "/..": false, p.Tree + "/.": false,
	} {
		if got := Removable(s, p, false, "/home/admin", path); got != want {
			t.Errorf("Removable(%q) = %v, want %v", path, got, want)
		}
	}
	if !Removable(s, p, true, "", root+"/anything") || Removable(s, p, true, "", "/etc/passwd") {
		t.Error("the sandbox branch")
	}
	empty := p
	empty.Root = ""
	if Removable(s, empty, true, "", "/etc/passwd") || Removable(s, empty, true, "", "/usr/bin/env") {
		t.Error("an empty ABOX_ROOT made every absolute path removable")
	}
}

// The recorded tmpfiles.d files, /run/abox-svc and the agents' user manager's drop-in are removable outside
// test mode too, their neighbours are not.
func TestRemovableTakesTheTmpfilesFileAndTheProvidersFolder(t *testing.T) {
	p := pathsAt(t, t.TempDir())
	p.Root = ""
	s := sys.Session{FS: sys.OSFS{NoSync: true}}
	for path, want := range map[string]bool{
		TmpfilesConf: true, HarnessRunConf: true, ext.SvcRoot: true, ext.SvcRoot + "/repo-host/github.sock": true,
		p.Systemd + "/user@1002.service.d/abox-wall.conf": true, p.Systemd + "/user@1002.service.d": false,
		p.Systemd + "/user@1002.service.d/other.conf": false, "/usr/lib/tmpfiles.d/other.conf": false, "/usr/lib/tmpfiles.d": false,
		"/run/abox-other": false, ext.SvcRoot + "-x": false, "/run": false,
	} {
		if got := Removable(s, p, false, "/home/admin", path); got != want {
			t.Errorf("Removable(%q) = %v, want %v", path, got, want)
		}
	}
}

func uninstallWorld(t *testing.T, first ...func(run *systest.FakeRunner, p box.Paths)) (*Uninstall, box.Paths, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	p := pathsAt(t, root)
	var out, errs bytes.Buffer
	run := &systest.FakeRunner{}
	for _, f := range first { // rules that must win over the catch-alls below
		f(run, p)
	}
	run.On("getent").Exits(2)
	run.On("systemctl", "--version").Prints("systemd 255 (255.4-1ubuntu8)\n") // the sandbox's probe: no PrivatePIDs=
	run.On("systemctl")
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: run, Getenv: func(string) string { return "" }, Out: &out, Err: &errs,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
	b := apply.New(context.Background(), s, p, false)
	acct := &Account{Ctx: context.Background(), S: s, P: p, Box: b, Test: false, Out: &out, Err: &errs}
	return &Uninstall{Ctx: context.Background(), S: s, P: p, Box: b, Acct: acct}, p, &out, &errs
}

// A removal under the service account's home never follows a link planted in a parent.
func TestRemoveUnderTheHomeFollowsNoLink(t *testing.T) {
	u, p, _, _ := uninstallWorld(t)
	outside := t.TempDir()
	victim := filepath.Join(outside, "state", "keep")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Home, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, p.Home+"/.local"); err != nil {
		t.Fatal(err)
	}
	_ = u.remove(p.Home + "/.local/state")
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("a removal under the home went through a link: %v", err)
	}
}

func TestKeepWorkspaceRefusesADangerousDestination(t *testing.T) {
	u, p, _, _ := uninstallWorld(t)
	u.Test = true // the sandbox: no admin to give the copies to
	if err := os.MkdirAll(p.Home+"/workspace/o__r", 0o750); err != nil {
		t.Fatal(err)
	}
	link, via, existing := filepath.Join(t.TempDir(), "dest"), filepath.Join(t.TempDir(), "ws"), filepath.Join(t.TempDir(), "private")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.Home, via); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	for dest, why := range map[string]string{
		p.Home + "/copy": "into the service account's home", p.Home: "into the service account's home",
		filepath.Join(via, "kept", "deeper"): "into the service account's home", existing: "does not exist yet",
		link: "it is a symbolic link", "relative/dir": "needs an absolute directory",
	} {
		if err := u.copyWorkspace(dest); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", dest, err)
		}
	}
	if info, _ := os.Stat(existing); info.Mode().Perm() != 0o700 {
		t.Errorf("the existing destination's mode became %o", info.Mode().Perm())
	}
	fresh := filepath.Join(t.TempDir(), "a", "b")
	if err := u.copyWorkspace(fresh); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(fresh + "/o__r"); err != nil || !info.IsDir() {
		t.Errorf("the copy: %v", err)
	}
}

func TestPurgeRetainedRefusesAnUnsafeCredentialName(t *testing.T) {
	root := t.TempDir()
	p := pathsAt(t, root)
	var out, errs bytes.Buffer
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &errs, Getenv: func(string) string { return "" }}
	for _, dir := range []string{p.StateDir, p.Credstore, p.LogDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(root, "etc", "shadow")
	if err := os.WriteFile(victim, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(p.Credstore, box.CredentialFile("hindsight_db_password"))
	if err := os.WriteFile(kept, []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := `{"schema":"abox/retained@1","paths":["` + p.LogDir + `","/etc"],"credentials":["hindsight_db_password","../../shadow"]}`
	if err := os.WriteFile(p.Retained, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := purgeRetained(s, p, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.LogDir); err != nil || !strings.Contains(out.String(), "  remove  "+p.LogDir+"\n") {
		t.Fatalf("the dry run: %v %q", err, out.String())
	}
	out.Reset()
	errs.Reset()
	if err := purgeRetained(s, p, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("a credential name with ../ reached a file outside the store")
	}
	for _, gone := range []string{p.LogDir, kept, p.Retained} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived", gone)
		}
	}
	if !strings.Contains(errs.String(), "not removing the kept path /etc") ||
		!strings.Contains(errs.String(), `not removing the credential "../../shadow": its name is not safe`) ||
		!strings.HasSuffix(out.String(), "✓ Removed what the uninstall kept · 2 path(s)\nThe admin's ~/.abox, the packages abox installed, the accounts and the adopted credentials stay, if the uninstall kept them.\n") {
		t.Errorf("out %q errs %q", out.String(), errs.String())
	}
}

func runWorld(t *testing.T, members string, first ...func(run *systest.FakeRunner, p box.Paths)) (*Uninstall, box.Paths, *systest.FakeRunner) {
	t.Helper()
	u, p, _, _ := uninstallWorld(t, first...)
	run := u.S.Runner.(*systest.FakeRunner)
	run.On("docker")
	run.On("apt-get")
	if err := os.MkdirAll(p.Etc, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{"schema":"abox/instance@1","schema_version":1,"install_id":"0b1c2d3e-4f50-4a61-8b72-9c83d94ea5f6",` +
		`"admin":{"name":"tester","home":"` + p.Root + `/home/tester"},"paths":[],"units":[],"secrets":{"key":null,"items":[]},` +
		`"packages":[],"apt_sources":[]` + members + `}`
	if err := os.WriteFile(p.Instance, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return u, p, run
}

// withAccount is a runWorld rule: getent finds the service account.
func withAccount(run *systest.FakeRunner, p box.Paths) {
	run.On("getent", "passwd", "abox").Prints("abox:x:1001:1001:abox-service-account:" + p.Home + ":/usr/sbin/nologin\n")
}

const jqPackage = `"packages":[{"name":"jq","provenance":"created"}]`

// editInstance replaces, once each, every old text in the instance manifest with the new one after it.
func editInstance(t *testing.T, p box.Paths, oldNew ...string) {
	t.Helper()
	raw, err := os.ReadFile(p.Instance)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for i := 0; i+1 < len(oldNew); i += 2 {
		if !strings.Contains(doc, oldNew[i]) {
			t.Fatalf("no %s in the instance manifest:\n%s", oldNew[i], doc)
		}
		doc = strings.Replace(doc, oldNew[i], oldNew[i+1], 1)
	}
	if err := os.WriteFile(p.Instance, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNoRecordedAccountDoesNotStopTheUninstall(t *testing.T) {
	u, p, run := runWorld(t, "", withAccount)
	u.Opt = UninstallOptions{Yes: true}
	if err := u.Run(); err != nil {
		t.Fatalf("the uninstall stopped: %v", err)
	}
	if _, err := os.Stat(p.Etc); !os.IsNotExist(err) {
		t.Error("/etc/abox survived: the uninstall did not finish")
	}
	if !strings.Contains(u.S.Err.(*bytes.Buffer).String(), "the instance manifest records no service account") {
		t.Errorf("no warning: %q", u.S.Err.(*bytes.Buffer).String())
	}
	if run.Called("userdel --remove abox") {
		t.Error("an unrecorded account was removed")
	}
}

func TestReviewRoundRules(t *testing.T) {
	for _, a := range []ServiceAccount{{"abox", "x", "abox", "/home/abox"}, {"abox", "1001", "", "/home/abox"}, {"abox", "1001", "abox", "/"},
		{"abox", "1001", "abox", "/home/../etc"}, {"Abox", "1001", "abox", "/home/abox"}, {"abox", "1001", "abox", "home/abox"}} {
		if a.Check() == nil {
			t.Errorf("%+v was accepted", a)
		}
	}
	if (ServiceAccount{"abox-2", "1002", "abox-2", "/home/abox-2"}).Check() != nil {
		t.Error("a plain account was refused")
	}
}

func TestUninstallEdgesOfTheManifest(t *testing.T) {
	// a non-abox unit is refused and named as a leftover; a shared credential and an admin file stay; an unsafe package name never reaches apt-get
	u, p, run := runWorld(t, `,"units":["evil.service"],"secrets":{"key":"host","items":[{"name":"github_token","file":"/x.cred","provenance":"adopted"}]},`+
		`"packages":[{"name":"-oDPkg::Pre-Invoke=touch /pwned","provenance":"created"},{"name":"jq","provenance":"created"}],"files":[{"path":"`+
		`ADMIN/.abox/config.json","kind":"file","target":null,"provenance":"created"}]`)
	editInstance(t, p, `"units":[],`, ``, `"secrets":{"key":null,"items":[]},`, ``, `"packages":[],`, ``, "ADMIN", p.Root+"/home/tester")
	if err := os.MkdirAll(p.Systemd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Systemd+"/evil.service", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u.Opt = UninstallOptions{Yes: true, PurgePackages: true}
	if err := u.Run(); err != nil {
		t.Fatal(err)
	}
	out, errs := u.S.Out.(*bytes.Buffer).String(), u.S.Err.(*bytes.Buffer).String()
	for _, want := range []string{"   kept shared/adopted credential github_token (provenance adopted)\n",
		"   kept admin file " + p.Root + "/home/tester/.abox/config.json (use --purge-config to remove)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %q", want, out)
		}
	}
	for _, want := range []string{p.Systemd + "/evil.service is not removed, because abox did not record it",
		"uninstall finished but these recorded paths still exist: " + p.Systemd + "/evil.service\n",
		`not removing the package "-oDPkg::Pre-Invoke=touch /pwned": its name is not safe`} {
		if !strings.Contains(errs, want) {
			t.Errorf("no %q in %q", want, errs)
		}
	}
	if !run.Called("apt-get remove -y jq") {
		t.Errorf("jq was not removed: %v", run.Calls())
	}
	for _, c := range run.Calls() {
		if strings.Contains(c, "Pre-Invoke") {
			t.Errorf("an unsafe package name reached a command: %s", c)
		}
	}
}

func TestUninstallRefusesAnEmptyManifestAndStopsOnAFailedRemove(t *testing.T) {
	u, p, _ := runWorld(t, "")
	if err := os.WriteFile(p.Instance, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := u.Run(); err == nil || !strings.Contains(err.Error(), "is not a valid abox/instance@1 manifest") {
		t.Errorf("an empty manifest: %v", err)
	}
	u, p, _ = runWorld(t, "", func(run *systest.FakeRunner, _ box.Paths) { run.On("apt-get").Exits(100) })
	editInstance(t, p, `"packages":[]`, jqPackage)
	u.Opt = UninstallOptions{Yes: true, PurgePackages: true}
	if err := u.Run(); err == nil || !strings.Contains(err.Error(), "apt-get remove -y jq failed (exit 100)") {
		t.Errorf("a failed apt-get: %v", err)
	}
}

// purge-retained refuses while a box is installed over what an uninstall kept, even as a dry run.
func TestPurgeRetainedRefusesWhileABoxIsInstalled(t *testing.T) {
	root := t.TempDir()
	p := pathsAt(t, root)
	for _, dir := range []string{p.StateDir, p.Credstore, p.LogDir, p.Etc} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(p.Credstore, box.CredentialFile("hindsight_db_password"))
	for f, data := range map[string]string{
		kept:       "sealed",
		p.Instance: `{"schema":"abox/instance@1"}`,
		p.Retained: `{"schema":"abox/retained@1","paths":["` + p.LogDir + `"],"credentials":["hindsight_db_password"]}`,
	} {
		if err := os.WriteFile(f, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dry := range []bool{true, false} {
		var out, errs bytes.Buffer
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &errs, Getenv: func(string) string { return "" }}
		err := purgeRetained(s, p, false, dry)
		if err == nil || err.Error() != "a box is installed here ("+p.Instance+"), and it uses the data and credentials that an earlier uninstall kept. "+
			"Nothing was removed. Uninstall it first with sudo abox uninstall" {
			t.Errorf("dry %v: %v", dry, err)
		}
		if out.Len() != 0 || errs.Len() != 0 {
			t.Errorf("dry %v said %q %q", dry, out.String(), errs.String())
		}
		for _, still := range []string{p.LogDir, kept, p.Retained, p.StateDir} {
			if _, err := os.Stat(still); err != nil {
				t.Errorf("dry %v: %s removed", dry, still)
			}
		}
	}
	if err := os.Remove(p.Instance); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &out, Getenv: func(string) string { return "" }}
	if err := purgeRetained(s, p, false, false); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{p.LogDir, kept, p.Retained} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("after the uninstall: %s survived", gone)
		}
	}
}

// The purge of what an uninstall kept leaves no empty folder of an extension's id, which `ext add` would refuse; a folder
// that holds something else stays.
func TestPurgeRetainedLeavesNoEmptyFolderOfAnExtension(t *testing.T) {
	root := t.TempDir()
	p := pathsAt(t, root)
	lib, held := filepath.Join(root, "var/lib/deep/data"), filepath.Join(root, "var/backups/deep/dumps")
	for _, f := range []string{filepath.Join(lib, "db"), filepath.Join(held, "dump"), filepath.Join(root, "var/backups/deep/theirs")} {
		writeTestFile(t, f, "x", 0o600)
	}
	writeTestFile(t, p.Retained, `{"schema":"abox/retained@1","extension_data":["`+lib+`","`+held+`"]}`, 0o600)
	var out bytes.Buffer
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &out, Getenv: func(string) string { return "" }}
	if err := purgeRetained(s, p, false, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for dir, stays := range map[string]bool{"var/lib/deep": false, "var/lib": true, "var/backups/deep/dumps": false, "var/backups/deep/theirs": true} {
		if _, err := os.Lstat(filepath.Join(root, dir)); (err == nil) != stays {
			t.Errorf("%s there %v\n%s", dir, err == nil, out.String())
		}
	}
}

func TestPurgeRetainedRemovesTheStateDirectory(t *testing.T) {
	root := t.TempDir()
	p := pathsAt(t, root)
	dump := filepath.Join(p.StateDir, "upgrades", "20261114T045317Z", "backup", "hindsight.dump")
	if err := os.MkdirAll(filepath.Dir(dump), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{dump, filepath.Join(p.StateDir, "hindsight.fingerprint")} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p.Retained, []byte(`{"schema":"abox/retained@1","paths":[],"credentials":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &errs, Getenv: func(string) string { return "" }}
	if err := purgeRetained(s, p, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "  remove  "+p.Retained+"\n  remove  "+p.StateDir+" (abox's state: the upgrade snapshots)\nDry run: nothing was removed.\n") {
		t.Errorf("the dry run: %q", out.String())
	}
	if _, err := os.Stat(dump); err != nil {
		t.Fatal("the dry run removed something")
	}
	if err := purgeRetained(s, p, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.StateDir); !os.IsNotExist(err) {
		t.Errorf("the state directory survived: %v", err)
	}
}

// The upgrade snapshots are data: --purge-data removes them even when the state directory stays.
func TestPurgeDataRemovesTheUpgradeSnapshots(t *testing.T) {
	for _, purge := range []bool{true, false} {
		u, p, _ := runWorld(t, "")
		dump := filepath.Join(UpgradeSnapshots(p), "20261116T140713Z", "backup", "hindsight.dump")
		if err := os.MkdirAll(filepath.Dir(dump), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dump, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		editInstance(t, p, `"packages":[]`, jqPackage)
		u.Opt = UninstallOptions{Yes: true, PurgeData: purge}
		u.Test = true
		if err := u.Run(); err != nil {
			t.Fatalf("purge %v: %v", purge, err)
		}
		if _, err := os.Stat(p.Retained); err != nil {
			t.Fatalf("purge %v: no retained record: %v", purge, err)
		}
		_, err := os.Stat(UpgradeSnapshots(p))
		data, _ := os.ReadFile(p.Retained)
		if purge {
			if !os.IsNotExist(err) {
				t.Errorf("--purge-data kept the upgrade snapshots: %v", err)
			}
			continue
		}
		if err != nil {
			t.Errorf("the upgrade snapshots were removed without --purge-data: %v", err)
		}
		if !strings.Contains(string(data), UpgradeSnapshots(p)) {
			t.Errorf("the kept snapshots are not in the retained record:\n%s", data)
		}
	}
}

func TestTheRetainedRecordKeepsTheKeyMode(t *testing.T) {
	for _, c := range []struct {
		name, key string
		opt       UninstallOptions
		want      any
	}{
		{"every credential kept", `"tpm2"`, UninstallOptions{Yes: true, KeepCredentials: true}, "tpm2"},
		{"every credential kept, host", `"host"`, UninstallOptions{Yes: true, KeepCredentials: true}, "host"},
		{"no mode recorded", `null`, UninstallOptions{Yes: true, KeepCredentials: true}, nil},
		{"none kept", `"tpm2"`, UninstallOptions{Yes: true}, nil},
	} {
		u, p, _ := runWorld(t, "", withAccount)
		secrets := `"secrets":{"key":` + c.key + `,"items":[{"name":"hindsight_db_password","file":"` +
			filepath.Join(p.Credstore, "abox-hindsight-db-password.cred") + `","provenance":"created"}]}`
		editInstance(t, p, `"secrets":{"key":null,"items":[]}`, secrets, `"packages":[]`, jqPackage)
		u.Opt = c.opt
		u.Test = true // the sandbox's own owner, not root's
		if err := u.Run(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		data, err := os.ReadFile(p.Retained)
		if err != nil {
			if c.want == nil && os.IsNotExist(err) {
				t.Errorf("%s: no retained record", c.name)
				continue
			}
			t.Fatalf("%s: %v", c.name, err)
		}
		retained, _ := box.ParseDoc(data)
		key, has := retained.(*box.Object).Get("credential_key")
		if c.want == nil && has || c.want != nil && key != c.want {
			t.Errorf("%s: credential_key %v (%v), want %v:\n%s", c.name, key, has, c.want, data)
		}
		if has && !strings.HasSuffix(strings.TrimSpace(string(data)), `"credential_key": "`+fmt.Sprint(c.want)+`"`+"\n}") {
			t.Errorf("%s: not appended last:\n%s", c.name, data)
		}
	}
}

// The probes' records and the outside catalog go even when the state directory stays (a reinstall must not show them).
func TestUninstallRemovesTheProbesRecordsAndTheCatalogs(t *testing.T) {
	for _, dry := range []bool{false, true} {
		u, p, _ := runWorld(t, "", withAccount)
		editInstance(t, p, `"packages":[]`, jqPackage)
		probes, outside := filepath.Join(p.StateDir, box.ProbesFile), box.OutsideCatalog(p)
		writeTestFile(t, probes, `{"v":1,"probes":{"github_token":{"at":"2026-11-17T00:00:00Z","ok":true,"verdict":"ok"}}}`+"\n", 0o600)
		writeTestFile(t, filepath.Join(outside, "hello", "tree", "extension.json"), `{}`, 0o644)
		u.Opt = UninstallOptions{Yes: true, DryRun: dry}
		u.Test = true
		if err := u.Run(); err != nil {
			t.Fatalf("dry=%v: %v", dry, err)
		}
		for _, path := range []string{probes, outside} {
			if _, err := os.Stat(path); dry && err != nil || !dry && !os.IsNotExist(err) {
				t.Errorf("dry=%v: %s: %v", dry, path, err)
			}
		}
		if _, err := os.Stat(p.Retained); !dry && err != nil {
			t.Errorf("no retained record (the state directory was meant to stay): %v", err)
		}
	}
}

// An uninstall keeps an outside extension's supplied credential (unless --purge-data) and records it in retained.json,
// as every extension's: the record holds no host's mode, and the closing says no host's words.
func TestUninstallKeepsAnOutsideExtensionsSuppliedCredential(t *testing.T) {
	for _, purge := range []bool{false, true} {
		var cred string
		files := helloTree()
		files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"data":`,
			`"credentials": {"hello_token": {"supplied": true}}, "data":`, 1))
		manifest := compactJSON(t, files["extension.json"])
		m, err := ext.Parse(files["extension.json"], "")
		if err != nil {
			t.Fatal(err)
		}
		u, p, _ := helloUninstall(t, `,"secrets":{"key":"host","items":[{"name":"hello_token","file":"CRED","provenance":"created"}]}`+
			`,"extensions":{"hello":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"x","status":"installed","digest":"`+
			ext.DigestFiles(files)+`","manifest":`+manifest+`,"journal":`+journalOf(t, manifest,
			entryWith(ext.KindCredential, "hello_token", ext.EntryData{KeepWithData: m.Credentials["hello_token"].Kept()}))+`}}`, files, purge,
			func(p box.Paths, run *systest.FakeRunner) {
				sandboxed(p, run)
				cred = filepath.Join(p.Credstore, "abox-hello-token.cred")
				editInstance(t, p, `"secrets":{"key":null,"items":[]},`, ``, "CRED", cred)
				writeTestFile(t, cred, "sealed\n", 0o600)
				// another extension's key sealed beside it, its configuration on its App: the chassis says nothing of it
				writeTestFile(t, filepath.Join(p.Credstore, "abox-github-app-key.cred"), "sealed\n", 0o600)
				writeTestFile(t, p.ConfigDeployed, `{"extensions":{"github":{"auth":"app"}}}`, 0o644)
			})
		_, statErr := os.Stat(cred)
		retained, _ := os.ReadFile(p.Retained)
		if purge {
			if !os.IsNotExist(statErr) {
				t.Errorf("--purge-data kept %s", cred)
			}
			continue
		}
		if statErr != nil || !strings.Contains(string(retained), `"hello_token"`) || strings.Contains(string(retained), "github") {
			t.Errorf("the supplied credential: %v\n%s", statErr, retained)
		}
		if out := u.S.Out.(*bytes.Buffer).String(); strings.Contains(strings.ToLower(out), "github") {
			t.Errorf("a host's words in the closing:\n%s", out)
		}
	}
}

// treeCatalog copies the release's catalog into the installed tree, where the engine reads it (never the source).
func treeCatalog(t *testing.T, p box.Paths) string {
	t.Helper()
	catalog := filepath.Join(p.Tree, "extensions")
	if err := os.MkdirAll(p.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sys.CopyTree(filepath.Join(repoRoot(t), "extensions"), catalog); err != nil {
		t.Fatal(err)
	}
	return catalog
}

// releaseManifest: the release's manifest of id as its record holds it.
func releaseManifest(t *testing.T, id string) string {
	t.Helper()
	cat, problems := ext.Load(sys.OSFS{NoSync: true}, filepath.Join(repoRoot(t), "extensions"), ext.OriginAbox)
	if problems != nil {
		t.Fatal(strings.Join(problems, "\n"))
	}
	data, err := cat[id].Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return compactJSON(t, data)
}

// journalOf: the journal (JSON) of an apply of manifest, entries numbered from 1.
func journalOf(t *testing.T, manifest string, entries ...ext.Entry) string {
	t.Helper()
	m, err := ext.Parse(json.RawMessage(manifest), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot(t), "extensions", m.ID, ext.ComposeFile)); err == nil {
		m.Compose = ext.ComposeFile
	}
	var first []ext.Entry
	if m.Data != nil {
		for _, d := range m.Data.Dirs {
			first = append(first, entry(ext.KindDataDir, d))
		}
	}
	for _, ref := range m.ImageRefs() {
		first = append(first, entry(ext.KindImage, ref))
	}
	if project := m.ComposeProject(); project != "" {
		first = append(first, entry(ext.KindCompose, project))
	}
	var j ext.Journal
	var seq int64
	for _, e := range append(first, entries...) {
		j.Assert(e, 1, &seq)
	}
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func compactJSON(t *testing.T, data []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, data); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func extUninstallWorld(t *testing.T, failBackup bool) (*Uninstall, box.Paths, *systest.FakeRunner) {
	t.Helper()
	docker, memory := releaseManifest(t, "docker"), releaseManifest(t, "hindsight")
	u, p, run := runWorld(t, `,"extensions":{`+
		`"docker":{"version":"1.0.0","options_hash":"x","status":"installed","v":3,"origin":"abox","manifest":`+docker+`,"journal":`+
		journalOf(t, docker, entryWith(ext.KindPackage, "docker-ce-rootless-extras", ext.EntryData{Provenance: "created"}))+`},`+
		`"hindsight":{"version":"1.0.0","options_hash":"y","status":"installed","v":3,"origin":"abox","manifest":`+memory+`,"journal":`+
		journalOf(t, memory, entry(ext.KindFile, "/etc/abox/hindsight.env"),
			entryWith(ext.KindCredential, "hindsight_db_password", ext.EntryData{KeepWithData: true}), entry(ext.KindUnit, "abox-hindsight.service"))+`}}`,
		func(run *systest.FakeRunner, p box.Paths) {
			catalog := treeCatalog(t, p)
			// Memory's hooks run sandboxed: the transient unit's program answers by these rules
			unwrapHooks(run, catalog)
			run.On(ext.NodeBin(p.Tree), ext.RunnerScript(p.Tree), "backup", "backup", filepath.Join(catalog, "hindsight", "main.ts")).Responds(func(c sys.Cmd) sys.Result {
				if failBackup {
					return sys.Result{ExitCode: 1}
				}
				_ = os.WriteFile(filepath.Join(c.Args[len(c.Args)-1], "hindsight-20261114-010203.dump"), []byte("PGDMP"), 0o600)
				return sys.Result{}
			})
			// Memory's Compose project, which its removal takes down
			run.On("docker", "info")
			run.On("docker", "compose")
		})
	u.Box.Src = repoRoot(t)
	u.Test = true
	// the agents' home, where Memory's plugin is (its removal reaches it there)
	if err := os.MkdirAll(filepath.Join(p.Root, "home", "abox-agent"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(p.Systemd, "abox-hindsight.service"), filepath.Join(p.Etc, "hindsight.env"),
		filepath.Join(p.Root, "var", "lib", "hindsight", "postgres", "PG_VERSION"), filepath.Join(p.Root, "var", "lib", "docker", "image"),
		u.Box.Store.File("hindsight_db_password")} {
		writeTestFile(t, f, "x\n", 0o600)
	}
	return u, p, run
}

// Dependents first, Memory's final backup before its Compose project goes down.
func TestUninstallRemovesTheExtensionsThroughTheEngine(t *testing.T) {
	u, p, run := extUninstallWorld(t, false)
	catalog := filepath.Join(p.Tree, "extensions")
	u.Opt = UninstallOptions{Yes: true}
	if err := u.Run(); err != nil {
		t.Fatal(err)
	}
	if errs := u.S.Err.(*bytes.Buffer).String(); errs != "" {
		t.Errorf("stderr:\n%s", errs)
	}
	calls := run.Calls()
	order := []string{ext.NodeBin(p.Tree) + " " + ext.RunnerScript(p.Tree) + " backup backup " + filepath.Join(catalog, "hindsight", "main.ts"),
		"docker compose -p abox-hindsight down --remove-orphans", "apt-get remove -y docker-ce-rootless-extras"}
	last := -1
	for _, want := range order {
		at := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, want) })
		if at <= last {
			t.Fatalf("%q at %d (after %d) in %q", want, at, last, calls)
		}
		last = at
	}
	for _, gone := range []string{filepath.Join(p.Systemd, "abox-hindsight.service"), filepath.Join(p.Etc, "hindsight.env")} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("still there: %s", gone)
		}
	}
	data := filepath.Join(p.Root, "var", "lib", "hindsight")
	for _, kept := range []string{filepath.Join(data, "postgres", "PG_VERSION"), u.Box.Store.File("hindsight_db_password"),
		filepath.Join(p.Root, "var", "lib", "docker", "image"), engine.FinalBackups(p)} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("not kept: %s", kept)
		}
	}
	out := u.S.Out.(*bytes.Buffer).String()
	for _, want := range []string{"   extension hindsight 1.0.0: remove\n", "   extension docker 1.0.0: remove\n",
		"   kept extension hindsight's data at " + data + " (use --purge-data to remove)\n",
		"   kept the backups at " + engine.FinalBackups(p) + " (use --purge-data to remove)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "abox ext purge") {
		t.Errorf("an uninstall points at abox ext purge:\n%s", out)
	}
	// abox's own extensions' kept data are retained like an outside one's (purge-retained finishes them)
	if retained, _ := os.ReadFile(p.Retained); !retainedHasData(retained, data) {
		t.Errorf("the retained record:\n%s", retained)
	}
}

func retainedHasData(retained []byte, path string) bool {
	r, err := box.ReadRetained(retained)
	return err == nil && slices.Contains(r.ExtensionData, path)
}

func TestUninstallPurgesTheExtensionsData(t *testing.T) {
	u, p, run := extUninstallWorld(t, false)
	u.Opt = UninstallOptions{Yes: true, PurgeData: true}
	if err := u.Run(); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(run.Calls(), func(c string) bool { return strings.Contains(c, filepath.Join("hindsight", "hooks", "backup.ts")) }) {
		t.Errorf("a purge ran the final backup: %q", run.Calls())
	}
	// Docker's data go like any extension's: abox created its packages
	for _, gone := range []string{filepath.Join(p.Root, "var", "lib", "hindsight"), u.Box.Store.File("hindsight_db_password"), engine.FinalBackups(p),
		filepath.Join(p.Root, "var", "lib", "docker")} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("purge left %s", gone)
		}
	}

	u, _, _ = extUninstallWorld(t, true)
	u.Opt = UninstallOptions{Yes: true}
	if err := u.Run(); err != nil {
		t.Fatal(err)
	}
	if errs := u.S.Err.(*bytes.Buffer).String(); !strings.Contains(errs, "the final backup of hindsight failed") {
		t.Errorf("stderr:\n%s", errs)
	}

	u, p, run = extUninstallWorld(t, false)
	u.Opt = UninstallOptions{DryRun: true}
	if err := u.Run(); err != nil {
		t.Fatal(err)
	}
	out := u.S.Out.(*bytes.Buffer).String()
	for _, want := range []string{"would: remove extension hindsight 1.0.0\n  - compose project abox-hindsight\n  - unit abox-hindsight.service\n",
		"  = data kept: /var/lib/hindsight /var/backups/hindsight (use --purge-data to remove)\n",
		"would: remove extension docker 1.0.0\n",
		"  = data kept: /var/lib/docker /var/lib/containerd ~/.local/share/docker (use --purge-data to remove)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "abox ext purge") {
		t.Errorf("an uninstall's dry run points at abox ext purge:\n%s", out)
	}
	for _, c := range run.Calls() {
		if strings.Contains(c, "/hooks/") {
			t.Errorf("a dry run ran %q", c)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Etc, "hindsight.env")); err != nil {
		t.Errorf("a dry run removed a file: %v", err)
	}
}

// A dry run reads the manifest before the extensions' removals: the packages they would remove are not purged again.
func TestUninstallDryRunLeavesTheExtensionsPackagesToTheirRemoval(t *testing.T) {
	for _, opt := range []UninstallOptions{{DryRun: true}, {DryRun: true, PurgePackages: true}} {
		u, p, _ := extUninstallWorld(t, false)
		editInstance(t, p, `"packages":[]`, `"packages":[{"name":"curl","provenance":"created"},`+
			`{"name":"docker-ce","provenance":"created"},{"name":"docker-ce-rootless-extras","provenance":"created"}]`)
		u.Opt = opt
		if err := u.Run(); err != nil {
			t.Fatal(err)
		}
		out := u.S.Out.(*bytes.Buffer).String()
		want := "would keep packages: curl docker-ce\n"
		if opt.PurgePackages {
			want = "would: apt-get remove -y curl\nwould: apt-get remove -y docker-ce\n"
		}
		if !strings.Contains(out, want) {
			t.Errorf("%+v: want %q in:\n%s", opt, want, out)
		}
		if strings.Count(out, "docker-ce-rootless-extras") != 1 {
			t.Errorf("%+v: docker-ce-rootless-extras not only under its extension's removal:\n%s", opt, out)
		}
	}
}

func TestTheUninstallersRemovalsWaitForAnotherApt(t *testing.T) {
	var out bytes.Buffer
	run := &systest.FakeRunner{}
	run.On("apt-get", "remove")
	busy, slept := 1, 0
	u := &Uninstall{Ctx: context.Background(), S: sys.Session{Runner: run, Out: &out, Err: &out},
		AptBusy: func() (sys.AptHolder, bool) {
			busy--
			return sys.AptHolder{Lock: "/var/lib/dpkg/lock", Pid: 4242, Name: "apt-get"}, busy >= 0
		},
		Sleep: func(time.Duration) { slept++ }}
	if err := u.aptRemove("ripgrep"); err != nil || slept != 1 || !run.Called("apt-get remove -y ripgrep") ||
		!strings.Contains(out.String(), "waiting for apt or dpkg to finish (") {
		t.Errorf("%v slept %d %q:\n%s", err, slept, run.Calls(), out.String())
	}
	u.Opt.DryRun, busy = true, 5
	out.Reset()
	if err := u.aptRemove("jq"); err != nil || slept != 1 || out.String() != "would: apt-get remove -y jq\n" {
		t.Errorf("dry run: %v slept %d %q", err, slept, out.String())
	}
}

func helloWithKeptCredential() map[string][]byte {
	files := helloTree()
	files["extension.json"] = []byte(strings.Replace(string(files["extension.json"]), `"data":`,
		`"credentials": {"hello_db": {"generate": "hex32", "keep_with_data": true}}, "data":`, 1))
	return files
}

// helloUninstall uninstalls a box recording the outside extension hello (in members), its data under /var/lib/hello.
func helloUninstall(t *testing.T, members string, files map[string][]byte, purge bool, before func(p box.Paths, run *systest.FakeRunner)) (*Uninstall, box.Paths, string) {
	t.Helper()
	u, p, run := runWorld(t, members, withAccount)
	if before != nil {
		before(p, run)
	}
	u.Box.Src = repoRoot(t)
	u.Test = true
	writeOutside(t, p, "hello", files)
	data := filepath.Join(p.Root, "var", "lib", "hello")
	writeTestFile(t, filepath.Join(data, "db"), "x\n", 0o600)
	u.Opt = UninstallOptions{Yes: true, PurgeData: purge}
	if err := u.Run(); err != nil {
		t.Fatalf("purge %v: %v\n%s", purge, err, u.S.Err.(*bytes.Buffer).String())
	}
	return u, p, data
}

func sandboxed(_ box.Paths, run *systest.FakeRunner) { run.On("systemd-run") }

func TestUninstallKeepsTheCredentialKeptWithTheData(t *testing.T) {
	for _, purge := range []bool{false, true} {
		var cred string
		manifest := compactJSON(t, helloWithKeptCredential()["extension.json"])
		_, p, _ := helloUninstall(t, `,"secrets":{"key":"host","items":[{"name":"hello_db","file":"CRED","provenance":"created"}]}`+
			`,"extensions":{"hello":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"x","status":"installed","digest":"`+
			ext.DigestFiles(helloWithKeptCredential())+`","manifest":`+manifest+`,"journal":`+journalOf(t, manifest,
			entryWith(ext.KindCredential, "hello_db", ext.EntryData{KeepWithData: true}))+`}}`, helloWithKeptCredential(), purge,
			func(p box.Paths, run *systest.FakeRunner) {
				sandboxed(p, run)
				cred = filepath.Join(p.Credstore, "abox-hello-db.cred")
				editInstance(t, p, `"secrets":{"key":null,"items":[]},`, ``, "CRED", cred)
				writeTestFile(t, cred, "sealed\n", 0o600)
			})
		_, err := os.Stat(cred)
		retained, _ := os.ReadFile(p.Retained)
		if purge {
			if !os.IsNotExist(err) {
				t.Errorf("--purge-data kept %s", cred)
			}
			continue
		}
		if err != nil || !strings.Contains(string(retained), `"hello_db"`) {
			t.Errorf("the credential kept with the data: %v\n%s", err, retained)
		}
	}
}

func TestUninstallSeesTheExtensionsRemovedWithTheirDataKept(t *testing.T) {
	for _, purge := range []bool{false, true} {
		manifest := compactJSON(t, helloTree()["extension.json"])
		u, p, data := helloUninstall(t, `,"extensions":{"hello":{"v":3,"origin":"outside","version":"1.0.0","status":"removed","digest":"`+
			ext.DigestFiles(helloTree())+`","manifest":`+manifest+`,"journal":`+journalOf(t, manifest)+`}}`, helloTree(), purge, nil)
		_, err := os.Stat(data)
		retained, _ := os.ReadFile(p.Retained)
		if purge {
			if !os.IsNotExist(err) {
				t.Errorf("--purge-data kept %s:\n%s%s", data, u.S.Out.(*bytes.Buffer).String(), u.S.Err.(*bytes.Buffer).String())
			}
			continue
		}
		if err != nil || !strings.Contains(string(retained), `"`+data+`"`) {
			t.Errorf("kept data not retained: %v\n%s", err, retained)
		}
	}
}

func TestUninstallRetainsAnOutsideExtensionsDataForPurgeRetained(t *testing.T) {
	for _, purge := range []bool{false, true} {
		manifest := compactJSON(t, helloTree()["extension.json"])
		u, p, data := helloUninstall(t, `,"extensions":{"hello":{"v":3,"origin":"outside","version":"1.0.0","options_hash":"x",`+
			`"status":"installed","digest":"`+ext.DigestFiles(helloTree())+`","manifest":`+manifest+`,"journal":`+
			journalOf(t, manifest)+`}}`, helloTree(), purge, sandboxed)
		retained, _ := os.ReadFile(p.Retained)
		_, err := os.Stat(data)
		if purge {
			if !os.IsNotExist(err) || strings.Contains(string(retained), "extension_data") {
				t.Errorf("--purge-data: %v\n%s", err, retained)
			}
			continue
		}
		if err != nil || !strings.Contains(string(retained), `"extension_data": [
    "`+data+`"
  ]`) {
			t.Fatalf("kept: %v\n%s", err, retained)
		}
		if out := u.S.Out.(*bytes.Buffer).String(); !strings.Contains(out, "   kept extension hello's data at "+data+" (use --purge-data to remove)\n") {
			t.Errorf("not said:\n%s", out)
		}
		doc := strings.Replace(string(retained), `"`+data+`"`, `"`+data+`", "`+p.Root+"/var/lib/dpkg/../x"+
			`", "`+filepath.Join(p.Root, "etc", "ssh")+`", "`+filepath.Join(p.Root, "var", "lib", "abox")+`"`, 1)
		if err := os.WriteFile(p.Retained, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		s := sys.Session{FS: sys.OSFS{NoSync: true}, Out: &out, Err: &errs, Getenv: func(string) string { return "" }}
		if err := purgeRetained(s, p, false, false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(data); !os.IsNotExist(err) {
			t.Errorf("purge-retained kept %s: %v", data, err)
		}
		for _, refused := range []string{p.Root + "/var/lib/dpkg/../x", filepath.Join(p.Root, "etc", "ssh"),
			filepath.Join(p.Root, "var", "lib", "abox")} {
			if !strings.Contains(errs.String(), "abox: warning: not removing the kept extension data "+refused+": it is not safe to remove\n") {
				t.Errorf("not refused: %s\n%s", refused, errs.String())
			}
		}
	}
}

// The uninstall removes the providers' groups after their accounts; --keep-account keeps both.
func TestUninstallRemovesTheProvidersGroups(t *testing.T) {
	for _, c := range []struct {
		name string
		opt  UninstallOptions
		want []string // the groupdel calls
	}{
		{"removed", UninstallOptions{Yes: true}, []string{"groupdel abox-repo-host-1", "groupdel abox-trigger-1", "groupdel abox-harness-opencode"}},
		{"a dry run", UninstallOptions{Yes: true, DryRun: true}, nil},
		{"--keep-account", UninstallOptions{Yes: true, KeepAccount: true}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			u, _, run := runWorld(t, "", func(run *systest.FakeRunner, p box.Paths) {
				for _, g := range []string{"abox-trigger-1", "abox-repo-host-1", "abox-harness-opencode"} {
					run.On("getent", "group", g).Prints(g + ":x:990:abox\n")
				}
				run.On("groupdel")
			})
			u.Opt = c.opt
			if err := u.Run(); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, call := range run.Calls() {
				if strings.HasPrefix(call, "groupdel abox-") {
					got = append(got, call)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("groupdel %q, want %q", got, c.want)
			}
			out := u.S.Out.(*bytes.Buffer).String()
			if c.opt.DryRun && !strings.Contains(out, "would: groupdel abox-trigger-1\n") {
				t.Errorf("the dry run:\n%s", out)
			}
		})
	}
}

// A provider group holding an account not abox's is kept, with a warning; a failing groupdel is a warning; both come
// after the retained record.
func TestUninstallKeepsAProviderGroupWithAMemberAndWritesTheRecord(t *testing.T) {
	u, p, run := runWorld(t, "", withAccount, func(run *systest.FakeRunner, p box.Paths) {
		run.On("getent", "group", "abox-trigger-1").Prints("abox-trigger-1:x:990:abox,bob\n")
		run.On("getent", "group", "abox-repo-host-1").Prints("abox-repo-host-1:x:991:\n")
		run.On("groupdel", "abox-repo-host-1").Exits(1).Complains("groupdel: cannot remove the group\n")
		run.On("groupdel")
	})
	secrets := `"secrets":{"key":"host","items":[{"name":"hindsight_db_password","file":"` +
		filepath.Join(p.Credstore, "abox-hindsight-db-password.cred") + `","provenance":"created"}]}`
	editInstance(t, p, `"secrets":{"key":null,"items":[]}`, secrets)
	u.Opt = UninstallOptions{Yes: true, KeepCredentials: true}
	u.Test = true
	if err := u.Run(); err != nil {
		t.Fatalf("the uninstall stopped: %v", err)
	}
	if _, err := os.Stat(p.Retained); err != nil {
		t.Errorf("no retained record: %v", err)
	}
	if run.Called("groupdel abox-trigger-1") {
		t.Error("a group with bob in it was deleted")
	}
	stderr := u.S.Err.(*bytes.Buffer).String()
	for _, want := range []string{
		"abox: warning: kept the group abox-trigger-1: bob is still in it (sudo groupdel abox-trigger-1 once it is not)\n",
		"abox: warning: groupdel abox-repo-host-1 failed: groupdel: cannot remove the group\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no %q in\n%s", want, stderr)
		}
	}
}

// A unit that does not disable, or a daemon-reload that fails, is said and the uninstall goes on; a unit already gone
// and reset-failed's answer say nothing.
func TestAFailedSystemctlIsSaidAndTheUninstallGoesOn(t *testing.T) {
	u, p, _ := runWorld(t, "", withAccount, func(run *systest.FakeRunner, p box.Paths) {
		run.On("systemctl", "disable", "--now", "abox-web.service").Complains("Failed to disable unit: Access denied\n").Exits(1)
		run.On("systemctl", "disable", "--now", "abox-gone.service").Complains("Failed to disable unit: Unit file abox-gone.service does not exist.\n").Exits(1)
		run.On("systemctl", "reset-failed").Exits(1)
		run.On("systemctl", "daemon-reload").Complains("Failed to reload daemon: Connection timed out\n").Exits(1)
	})
	editInstance(t, p, `"units":[]`, `"units":["abox-web.service","abox-gone.service"]`)
	u.Opt = UninstallOptions{Yes: true}
	if err := u.Run(); err != nil {
		t.Fatalf("the uninstall stopped: %v", err)
	}
	if _, err := os.Stat(p.Etc); !os.IsNotExist(err) {
		t.Error("/etc/abox survived: the uninstall did not finish")
	}
	stderr := u.S.Err.(*bytes.Buffer).String()
	for _, want := range []string{"abox: warning: systemctl disable --now abox-web.service: Failed to disable unit: Access denied\n",
		"abox: warning: systemctl daemon-reload: Failed to reload daemon: Connection timed out\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no %q in\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "abox-gone.service") || strings.Contains(stderr, "reset-failed") {
		t.Errorf("an absent unit or reset-failed was said:\n%s", stderr)
	}
}

// purgeRetained is purge-retained without a question or steps.
func purgeRetained(s sys.Session, p box.Paths, test, dry bool) error {
	return (&Purge{S: s, P: p, Test: test, Dry: dry}).Run()
}

// the uninstall removes the agents' user manager's recorded drop-in, and its folder once nothing else is
// in it; an admin's own drop-in beside it stays, its folder with it.
func TestUninstallRemovesTheUserManagersWall(t *testing.T) {
	for _, theirs := range []bool{false, true} {
		u, p, _ := runWorld(t, "", withAccount)
		dropIn := filepath.Join(p.Systemd, "user@1002.service.d", "abox-wall.conf")
		own := filepath.Join(filepath.Dir(dropIn), "admin.conf")
		writeTestFile(t, dropIn, "[Service]\n", 0o644)
		if theirs {
			writeTestFile(t, own, "[Service]\n", 0o644)
		}
		editInstance(t, p, `"packages":[]`, `"packages":[],"files":[{"path":"`+dropIn+`","kind":"file","provenance":"created"}]`)
		u.Opt = UninstallOptions{Yes: true}
		u.Test = true
		if err := u.Run(); err != nil {
			t.Fatalf("theirs=%v: %v", theirs, err)
		}
		if _, err := os.Stat(dropIn); !os.IsNotExist(err) {
			t.Errorf("theirs=%v: the drop-in stayed: %v", theirs, err)
		}
		_, dirErr := os.Stat(filepath.Dir(dropIn))
		_, ownErr := os.Stat(own)
		if theirs && (dirErr != nil || ownErr != nil) || !theirs && !os.IsNotExist(dirErr) {
			t.Errorf("theirs=%v: the folder %v, the admin's drop-in %v", theirs, dirErr, ownErr)
		}
	}
}
