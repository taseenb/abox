package apply

import (
	"bytes"
	"fmt"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/render"
)

// The units' templates are the tree's systemd/ files; paths, accounts and credential files come from this box.

var sleep = time.Sleep

func (b *Units) RenderUnit(template string) ([]byte, error) {
	data, err := b.S.FS.ReadFile(template)
	if err != nil {
		return nil, fmt.Errorf("the unit template %s is missing", template)
	}
	cfg := b.ProviderConfig()
	keys := b.Keys()
	v := box.UnitValuesOf(b.P)
	v.Agent = b.Agents()
	v.Dev = b.Dev()
	v.HarnessUnit, v.Harness = b.HarnessUnit(), b.harnessID()
	if strings.Contains(string(data), "__ABOX_HARNESSES__") {
		v.Harnesses = harnessPairs(b.Harnesses())
	}
	if strings.Contains(string(data), "__ABOX_HARNESS_SOCKETS__") {
		v.HarnessSockets = harnessSockets(b.Harnesses())
	}
	v.HarnessEnvPrefixes = strings.Join(box.HarnessEnvPrefixes(), ",")
	v.HarnessEnvKeys = strings.Join(box.HarnessEnvKeys(), ",")
	v.RepoHostEnvPrefixes = strings.Join(box.RepoHostEnvPrefixes(), ",")
	if text := string(data); strings.Contains(text, "__ABOX_WEB_USER__") || strings.Contains(text, "__ABOX_WEB_GROUP__") {
		v.Web = b.Web()
	}
	// a runtime directory named by a uid that is not known would be /run/user/
	if text := string(data); !testhooks.Test(b.S.Getenv) {
		// a verb that made its paths without the account (the credential verbs: auth use) asks the account database now
		if strings.Contains(text, "__ABOX_UID__") && v.UID == "" {
			v.UID = b.serviceUID()
		}
		if strings.Contains(text, "__ABOX_UID__") && v.UID == "" {
			return nil, fmt.Errorf("the service account %s has no uid, so abox cannot render %s. Does the account exist?", b.P.User, filepath.Base(template))
		}
		if strings.Contains(text, "__ABOX_AGENT_UID__") && v.Agent.UID == "" {
			return nil, fmt.Errorf("the agents' account %s has no uid, so abox cannot render %s. Does the account exist?", v.Agent.User, filepath.Base(template))
		}
	}
	if strings.Contains(string(data), "__ABOX_HARNESS_WALL__") {
		v.HarnessWall = HarnessWall(b.S.FS, b.P, v.Agent.Home)
	}
	if text := string(data); strings.Contains(text, "__ABOX_AGENT_PATH__") || strings.Contains(text, "__ABOX_AGENT_ENV__") {
		path, env, err := b.extensionsAgents()
		if err != nil {
			return nil, err
		}
		v.AgentPath, v.AgentEnv = path, env
	}
	// agentd's unit (the one template with the lines): every harness's keys, for the redaction of a run on any of them
	v.ProviderCredentials = box.CredentialLines(box.CredentialPairsOfAll(cfg, keys, b.P.Credstore))
	if strings.Contains(string(data), "__ABOX_LIMIT_") {
		v.Limits = box.UnitLimitsOf(b.capacity())
	}
	if text := string(data); strings.Contains(text, "__ABOX_SECRETS_PROXY_CREDENTIALS__") {
		recs, err := b.repoSecrets()
		if err != nil {
			return nil, err
		}
		v.SecretsProxyCredentials = box.SecretsProxyCredentialLines(recs, b.P.Credstore, b.Store.Has)
	}
	if strings.Contains(string(data), "__ABOX_FIREWALL_HELD__") {
		if v.HeldIDs, err = b.HeldIDs(); err != nil {
			return nil, err
		}
	}
	return []byte(box.RenderUnit(string(data), v)), nil
}

func (b *Units) InstallUnit(name, dest string) error {
	if dest == "" {
		dest = name
	}
	body, err := b.RenderUnit(UnitTemplate(b.Src, name))
	if err != nil {
		return err
	}
	if err := b.WriteRoot(filepath.Join(b.P.Systemd, dest), body, 0o644); err != nil {
		return err
	}
	return b.Record(func(in *box.Instance) error { in.AddUnit(dest); return nil })
}

func (b *Units) installUnits(names ...string) error {
	for _, n := range names {
		if err := b.InstallUnit(n, ""); err != nil {
			return err
		}
	}
	return nil
}

// InstallAgentUnits installs the daemon and its companions (the harness server is its extension's unit), and the
// extensions' slice (a static slice: their units start it; the workspace helper's reload reads it).
func (b *Units) InstallAgentUnits() error {
	if err := b.WriteCapacity(); err != nil {
		return err
	}
	if err := b.installUnits(box.ExtSliceUnit); err != nil {
		return err
	}
	if err := b.InstallWorkspaceHelper(); err != nil {
		return err
	}
	// agentd's own sockets (run-state@1's, the control API's): its unit wants them, nothing enables them
	if err := b.installUnits("abox-agentd.socket", box.ControlSocketUnit, "abox-agentd.service"); err != nil {
		return err
	}
	if err := b.ConvergeBackupTimer(); err != nil {
		return err
	}
	if err := b.InstallRestartOwed(); err != nil {
		return err
	}
	return b.ConvergeSecretsProxy(false)
}

// ConvergeBackupTimer installs the nightly backup's units and turns the timer on or off per backup.scheduled.
func (b *Units) ConvergeBackupTimer() error {
	if err := b.installUnits(box.BackupServiceUnit, box.BackupTimerUnit); err != nil {
		return err
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if !ReadConfig(b.S.FS, b.P.ConfigDeployed).BackupScheduled() {
		b.Disable(box.BackupTimerUnit)
		return nil
	}
	if b.Enable(box.BackupTimerUnit, true) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.BackupTimerUnit)
	}
	return nil
}

func (b *Units) InstallWorkspaceHelper() error {
	if err := b.installUnits(box.WorkspaceSocketUnit, box.WorkspaceServiceUnit); err != nil {
		return err
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if b.Enable(box.WorkspaceSocketUnit, true) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.WorkspaceSocketUnit)
	}
	return nil
}

// A new web socket starts with the server (Requires=); one whose port changed is restarted if running (systemd keeps
// the old listener until then).
func (b *Units) InstallWebUnit() error {
	path := filepath.Join(b.P.Systemd, box.WebSocketUnit)
	before, err := b.S.FS.ReadFile(path)
	existed := err == nil
	if err := b.installUnits(box.WebUnit, box.WebSocketUnit); err != nil {
		return err
	}
	if after, err := b.S.FS.ReadFile(path); existed && err == nil && !bytes.Equal(before, after) {
		if err := b.ReloadSystemd(); err != nil {
			return err
		}
		sys.SystemctlWarn(b.ctx(), b.S.Runner, b.Warn, "try-restart", box.WebSocketUnit)
	}
	return nil
}

// InstallAdminHelper: the web server's only way to change the box. With the web UI off nothing can connect (the socket
// is the web account's group's, and the helper answers abox-web.service alone).
func (b *Units) InstallAdminHelper() error {
	if err := b.installUnits(box.AdminSocketUnit, box.AdminServiceUnit); err != nil {
		return err
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if b.Enable(box.AdminSocketUnit, true) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.AdminSocketUnit)
	}
	return nil
}

func (b *Units) InstallServiceUnits() error {
	if err := b.InstallAgentUnits(); err != nil {
		return err
	}
	if err := b.InstallWebUnit(); err != nil {
		return err
	}
	return b.InstallAdminHelper()
}

// A 401 is enough; the doctor checks the rest. The test sandbox does not wait unless asked (ABOX_TEST_SERVER_LIVE=1).
func (b *Units) WaitForServer(timeout int) bool {
	ok, _ := b.WaitForServerWhy(timeout)
	return ok
}

// WaitForServerWhy is WaitForServer saying why it gave up: it stops at once when systemd restarted the server (waiting
// longer only repeats it), naming the restarts and the journal's last line.
func (b *Units) WaitForServerWhy(timeout int) (bool, string) {
	if testhooks.Test(b.S.Getenv) && testhooks.Getenv(b.S.Getenv, "ABOX_TEST_SERVER_LIVE") != "1" {
		return true, ""
	}
	if timeout < 0 {
		timeout = 30
		if v, err := strconv.Atoi(testhooks.Getenv(b.S.Getenv, "ABOX_SERVER_READY_TIMEOUT")); err == nil && v >= 0 {
			timeout = v
		}
	}
	for i := 0; i < timeout; i++ {
		if b.S.Net != nil && b.S.Net.PortFree(b.P.HarnessPort) != nil {
			return true, ""
		}
		if n := b.serverRestarts(); n > 0 {
			why := fmt.Sprintf("it exits at every start (%d restarts)", n)
			if last := b.serverLastLine(); last != "" {
				why += ": " + last
			}
			return false, why
		}
		sleep(time.Second)
	}
	return false, fmt.Sprintf("nothing listened within %d seconds", timeout)
}

// serverRestarts: systemd's automatic restarts of the server since its last start (0 when unknown).
func (b *Units) serverRestarts() int {
	res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "systemctl", Args: []string{"show", b.HarnessUnit(), "-p", "NRestarts", "--value"},
		Timeout: sys.TimeoutSystemctl})
	if err != nil || !res.OK() {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	return n
}

func (b *Units) serverLastLine() string {
	res, err := b.S.Runner.Run(b.ctx(), sys.Cmd{Name: "journalctl", Args: []string{"-u", b.HarnessUnit(), "-n", "1", "--no-pager", "-o", "cat"},
		Timeout: sys.TimeoutSystemctl})
	if err != nil || !res.OK() {
		return ""
	}
	return render.Safe(strings.TrimSpace(string(res.Stdout)))
}

// EnsureHomeDir goes through an os.Root of the home, so a link in the path that leads out of the home (one the account
// planted, or swapped in while this runs) is refused, never followed.
func (b *Units) EnsureHomeDir(path, owner, group, mode string) error {
	m, err := strconv.ParseUint(mode, 8, 32)
	if err != nil || m > 0o7777 {
		return fmt.Errorf("not a mode: %q", mode)
	}
	uid, gid := -1, -1
	if b.Owners {
		if uid, err = b.userID(owner); err != nil {
			return err
		}
		if gid, err = b.groupID(group); err != nil {
			return err
		}
	}
	home, err := sys.OpenHome(b.P.Home, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.EnsureDir(path, fs.FileMode(m))
}

func (b *Units) ensureDirIn(homeDir, path, owner, group string, mode fs.FileMode) error {
	uid, gid := -1, -1
	if b.Owners {
		var err error
		if uid, err = b.userID(owner); err != nil {
			return err
		}
		if gid, err = b.groupID(group); err != nil {
			return err
		}
	}
	home, err := sys.OpenHome(homeDir, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.EnsureDir(path, mode)
}

func (b *Units) EnsureAgentsHomeDir(path, mode string) error {
	m, err := strconv.ParseUint(mode, 8, 32)
	if err != nil || m > 0o7777 {
		return fmt.Errorf("not a mode: %q", mode)
	}
	home, err := b.agentsHome()
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.EnsureDir(path, fs.FileMode(m))
}

func (b *Units) userID(name string) (int, error) {
	if name == "root" {
		return 0, nil
	}
	if acct, ok := sys.LookupAccount(b.ctx(), b.S.Runner, name); ok {
		if id, err := strconv.Atoi(acct.UID); err == nil {
			return id, nil
		}
	}
	return 0, fmt.Errorf("user %s does not exist", name)
}

func (b *Units) groupID(name string) (int, error) {
	if name == "root" {
		return 0, nil
	}
	if id, ok := sys.LookupGroupID(b.ctx(), b.S.Runner, name); ok {
		if n, err := strconv.Atoi(id); err == nil {
			return n, nil
		}
	}
	return 0, fmt.Errorf("group %s does not exist", name)
}

func (b *Units) extensionsAgents() ([]string, map[string]string, error) {
	data, err := b.S.FS.ReadFile(b.P.Instance)
	if err != nil {
		return nil, nil, nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", b.P.Instance, err)
	}
	state, err := ext.StateOf(in)
	if err != nil {
		return nil, nil, err
	}
	path, env := state.Agents()
	return path, env, nil
}
