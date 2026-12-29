package apply

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

var proxyNow = time.Now

func (b *Box) repoSecrets() ([]box.RepoSecret, error) {
	in, err := box.LoadInstance(b.S.FS, b.P.Instance)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return in.RepoSecrets, nil
}

// ConvergeSecretsProxy matches the secrets proxy to the recorded repository secrets: with none, the units, files and CA
// key go; else the CA (reissued when bound hosts change or a month before expiry), bundle, bindings and units, then the
// socket that holds the port, then the environment, and the proxy, restarted when restart is set, anything changed, or
// it is not running. The environment points commands at the port, so it is there only while root holds the port.
func (b *Box) ConvergeSecretsProxy(restart bool) error {
	recs, err := b.repoSecrets()
	if err != nil {
		return err
	}
	hosts := box.BoundHosts(recs)
	if len(hosts) == 0 {
		_, err := b.removeSecretsProxy()
		return err
	}
	if err := b.EnsureRootDir(box.ProxyDir(b.P), 0o755); err != nil {
		return err
	}
	changed, socketChanged := false, false
	certPEM, _ := b.S.FS.ReadFile(box.ProxyCAFile(b.P))
	if !b.Store.Has(box.SecretsCAKey) || !box.ProxyCACurrent(certPEM, hosts, proxyNow()) {
		cert, key, err := box.NewProxyCA(hosts, proxyNow(), rand.Reader)
		if err != nil {
			return err
		}
		err = b.Store.Seal(box.SecretsCAKey, key)
		key.Destroy()
		if err != nil {
			return err
		}
		if err := b.WriteRoot(box.ProxyCAFile(b.P), cert, 0o644); err != nil {
			return err
		}
		certPEM, changed = cert, true
		b.Info("issued the box CA for %s. The secrets proxy makes certificates for these hosts only", strings.Join(box.PermittedDomains(hosts), ", "))
	}
	system, _ := b.S.FS.ReadFile(filepath.Join(b.P.Root, box.SystemCABundle))
	unit, err := b.RenderUnit(UnitTemplate(b.Src, box.SecretsProxyUnit))
	if err != nil {
		return err
	}
	socket, err := b.RenderUnit(UnitTemplate(b.Src, box.SecretsProxySocketUnit))
	if err != nil {
		return err
	}
	env := box.ProxyEnv(b.P)
	for _, f := range []struct {
		path string
		data []byte
		mode fs.FileMode
	}{
		{box.ProxyBundleFile(b.P), box.ProxyBundle(system, certPEM), 0o644},
		{box.ProxyBindingsFile(b.P), box.BindingsOf(recs).Format(), 0o644},
		{filepath.Join(box.ProxyDir(b.P), "binary"), b.binaryStamp(), 0o644},
		{filepath.Join(b.P.Systemd, box.SecretsProxyUnit), unit, 0o644},
		{filepath.Join(b.P.Systemd, box.SecretsProxySocketUnit), socket, 0o644},
	} {
		if old, err := b.S.FS.ReadFile(f.path); err == nil && bytes.Equal(old, f.data) {
			continue
		}
		if err := b.WriteRoot(f.path, f.data, f.mode); err != nil {
			return err
		}
		changed = true
		socketChanged = socketChanged || strings.HasSuffix(f.path, box.SecretsProxySocketUnit)
	}
	if err := b.Record(func(in *box.Instance) error {
		in.AddUnit(box.SecretsProxySocketUnit)
		in.AddUnit(box.SecretsProxyUnit)
		return nil
	}); err != nil {
		return err
	}
	socketUp := sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", box.SecretsProxySocketUnit) == nil
	old, err := b.S.FS.ReadFile(box.ProxyEnvFile(b.P))
	envCurrent := err == nil && bytes.Equal(old, env)
	if !restart && !changed && socketUp && envCurrent && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", box.SecretsProxyUnit) == nil {
		return nil
	}
	if err := sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload"); err != nil {
		return err
	}
	if !socketUp || socketChanged {
		if err := b.startProxySocket(); err != nil {
			return err
		}
	}
	if !envCurrent {
		if err := b.WriteRoot(box.ProxyEnvFile(b.P), env, 0o644); err != nil {
			return err
		}
	}
	if b.Enable(box.SecretsProxyUnit, false) != nil || sys.Systemctl(b.ctx(), b.S.Runner, "restart", box.SecretsProxyUnit) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.SecretsProxyUnit)
	}
	return nil
}

// startProxySocket binds the proxy's port as root; the service stops first, as systemd starts no socket of a running
// one. When the port is taken, the environment goes, so no command sends its traffic to whoever holds the port.
func (b *Box) startProxySocket() error {
	_ = sys.Systemctl(b.ctx(), b.S.Runner, "stop", box.SecretsProxyUnit)
	if b.Enable(box.SecretsProxySocketUnit, false) == nil && sys.Systemctl(b.ctx(), b.S.Runner, "restart", box.SecretsProxySocketUnit) == nil {
		return nil
	}
	if err := b.S.FS.Remove(box.ProxyEnvFile(b.P)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	addr := box.SecretsProxyAddr()
	uids, _ := sys.ListenOwners(sys.RootedProc{FS: b.S.FS, Root: b.P.Root}, netip.MustParseAddrPort(addr))
	for _, uid := range uids {
		if uid != 0 {
			return fmt.Errorf("a process of uid %d holds the secrets proxy's port %s, so the repository secrets are not in use. "+
				"Stop that process, then run sudo abox config sync", uid, addr)
		}
	}
	return fmt.Errorf("could not start %s, so the repository secrets are not in use. Run sudo systemctl status %s to see why, then sudo abox config sync",
		box.SecretsProxySocketUnit, box.SecretsProxySocketUnit)
}

func (b *Box) removeSecretsProxy() (bool, error) {
	removed := false
	b.remove(box.ProxyEnvFile(b.P)) // first: no command is sent to a port that is free again
	unit, socket := filepath.Join(b.P.Systemd, box.SecretsProxyUnit), filepath.Join(b.P.Systemd, box.SecretsProxySocketUnit)
	if _, err := b.S.FS.Lstat(unit); err == nil {
		removed = true
		b.Disable(box.SecretsProxyUnit, box.SecretsProxySocketUnit)
		b.remove(unit)
		b.remove(socket)
		if err := b.Record(func(in *box.Instance) error {
			in.RemoveUnit(box.SecretsProxyUnit)
			in.RemoveUnit(box.SecretsProxySocketUnit)
			return nil
		}); err != nil {
			return removed, err
		}
		if err := sys.Systemctl(b.ctx(), b.S.Runner, "daemon-reload"); err != nil {
			return removed, err
		}
	}
	if _, err := b.S.FS.Lstat(box.ProxyDir(b.P)); err == nil {
		removed = true
		if err := b.S.FS.RemoveAll(box.ProxyDir(b.P)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, err
		}
	}
	if b.Store.Has(box.SecretsCAKey) {
		return removed, b.Store.Remove(box.SecretsCAKey)
	}
	return removed, nil
}

// binaryStamp is the SHA-256 of the box's abox binary ("none" without one): a service that runs it (the secrets proxy,
// the gateway) keeps the stamp it started with, so a new binary restarts it.
func (b *Box) binaryStamp() []byte {
	data, err := b.S.FS.ReadFile(filepath.Join(b.P.Bin, "abox"))
	if err != nil {
		return []byte("none\n")
	}
	sum := sha256.Sum256(data)
	return []byte(hex.EncodeToString(sum[:]) + "\n")
}
