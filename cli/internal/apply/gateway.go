package apply

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The git gateway on the box: its unit, and its secret's two copies (sealed for the unit, and in the
// person's ~/.git-credentials), made by root. No argument, log line or message ever holds the secret.

// gatewayDev is the person's account, the gateway's only caller, read again (the account may be newer than Dev's).
func (b *Box) gatewayDev() box.DevAccount { return b.devNow() }

// ConvergeGateway makes the gateway's secret when a copy is missing or the two differ (a new one replaces both),
// writes the unit and its socket and starts them: the service is restarted when its text, the secret or the abox
// binary changed (its stamp is box.GatewayBinaryFile), or it is not running; the socket, which holds the port, is restarted only when its text changed (the service stops first and
// starts after it). It runs after the person's account exists, on every install and upgrade.
func (b *Box) ConvergeGateway() error {
	dev := b.gatewayDev()
	if b.Owners && dev.UID == "" {
		return fmt.Errorf("the person's account %s has no uid, so abox cannot make the gateway. Run sudo abox upgrade to make the account", dev.User)
	}
	home, err := b.openAccountHome(dev.User, dev.UID, dev.Group, dev.Home)
	if err != nil {
		if !b.Owners && errors.Is(err, fs.ErrNotExist) {
			// a test root without the person's home (a suite that runs this step without the accounts step)
			b.Warn("the person's home %s does not exist, so abox did not make the git gateway. Run sudo abox upgrade", dev.Home)
			return nil
		}
		return err
	}
	defer home.Close()
	changed := false
	if !b.gatewaySecretAgrees(home, dev) {
		if err := b.newGatewaySecret(home, dev); err != nil {
			return err
		}
		changed = true
	}
	text, err := b.RenderUnit(UnitTemplate(b.Src, box.GatewayUnit))
	if err != nil {
		return err
	}
	unit := []byte(box.RenderGatewayUnit(string(text), dev))
	if wrote, err := b.writeGatewayUnit(box.GatewayUnit, unit); err != nil {
		return err
	} else if wrote {
		changed = true
	}
	socket, err := b.RenderUnit(UnitTemplate(b.Src, box.GatewaySocketUnit))
	if err != nil {
		return err
	}
	_, absent := b.S.FS.Lstat(filepath.Join(b.P.Systemd, box.GatewaySocketUnit))
	socketWrote, err := b.writeGatewayUnit(box.GatewaySocketUnit, socket)
	if err != nil {
		return err
	}
	socketChanged := socketWrote && absent == nil // its text changed, not written for the first time
	// the binary's stamp is written only once the gateway restarted on it: a failed step before leaves the old stamp, so
	// the next converge restarts the gateway
	stamp, stale := b.gatewayStampStale()
	if stale {
		changed = true
	}
	if err := b.Record(func(in *box.Instance) error {
		in.AddUnit(box.GatewayUnit)
		in.AddUnit(box.GatewaySocketUnit)
		return nil
	}); err != nil {
		return err
	}
	socketUp := sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", box.GatewaySocketUnit) == nil
	if !changed && !socketWrote && socketUp && sys.Systemctl(b.ctx(), b.S.Runner, "is-active", "--quiet", box.GatewayUnit) == nil {
		return nil
	}
	if err := b.ReloadSystemd(); err != nil {
		return err
	}
	if !socketUp || socketChanged {
		// the socket binds its port again only when restarted, and the gateway it serves stops first; after it, the gateway's restart starts it
		_ = sys.Systemctl(b.ctx(), b.S.Runner, "stop", box.GatewayUnit)
		if b.Enable(box.GatewaySocketUnit, !socketUp) != nil ||
			(socketUp && sys.Systemctl(b.ctx(), b.S.Runner, "restart", box.GatewaySocketUnit) != nil) {
			b.Warn("could not start %s. Run sudo abox doctor", box.GatewaySocketUnit)
			return nil
		}
	}
	if b.Enable(box.GatewayUnit, false) != nil || sys.Systemctl(b.ctx(), b.S.Runner, "restart", box.GatewayUnit) != nil {
		b.Warn("could not start %s. Run sudo abox doctor", box.GatewayUnit)
		return nil
	}
	if !stale {
		return nil
	}
	return b.stampGatewayBinary(stamp)
}

// gatewayStampStale: the abox binary's stamp, and whether it differs from the one the gateway was started with (or
// there is none: its first start), so the service restarts on the new binary.
func (b *Box) gatewayStampStale() ([]byte, bool) {
	stamp := b.binaryStamp()
	old, err := b.S.FS.ReadFile(box.GatewayBinaryFile(b.P))
	return stamp, err != nil || !bytes.Equal(old, stamp)
}

// stampGatewayBinary writes the binary's stamp the gateway was just restarted on.
func (b *Box) stampGatewayBinary(stamp []byte) error {
	if err := b.EnsureRootDir(b.P.StateDir, 0o755); err != nil {
		return err
	}
	return b.WriteRoot(box.GatewayBinaryFile(b.P), stamp, 0o644)
}

// writeGatewayUnit writes one of the gateway's units when its text differs; true when it did.
func (b *Box) writeGatewayUnit(name string, text []byte) (bool, error) {
	path := filepath.Join(b.P.Systemd, name)
	if old, err := b.S.FS.ReadFile(path); err == nil && bytes.Equal(old, text) {
		return false, nil
	}
	return true, b.WriteRoot(path, text, 0o644)
}

// gatewaySecretAgrees: the secret is sealed, root's fingerprint is there, and the person's copy is a regular file
// whose secret has that fingerprint.
func (b *Box) gatewaySecretAgrees(home *sys.Home, dev box.DevAccount) bool {
	if !b.Store.Has(box.GatewaySecretCredential) {
		return false
	}
	fingerprint, err := b.S.FS.ReadFile(box.GatewayFingerprintFile(b.P))
	if err != nil {
		return false
	}
	data, info, err := home.ReadRegular(filepath.Join(dev.Home, box.GatewayCredentialsFile), box.GatewayCredentialsMax)
	if err != nil || info.Mode().Perm() != 0o600 {
		return false
	}
	defer secret.Wipe(data)
	sec, ok := box.GatewaySecretIn(data, dev.User)
	return ok && box.GatewayFingerprintMatches(fingerprint, sec)
}

// newGatewaySecret makes 32 random bytes (in hex: printable for git's store file) and writes both copies and root's
// fingerprint. The person's copy is one line among the person's other stored credentials, which are kept.
func (b *Box) newGatewaySecret(home *sys.Home, dev box.DevAccount) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	hexed := make([]byte, hex.EncodedLen(len(raw)))
	hex.Encode(hexed, raw)
	secret.Wipe(raw)
	defer secret.Wipe(hexed)
	sealed := secret.New(hexed)
	err := b.Store.SealLikeTheBox(box.GatewaySecretCredential, sealed)
	sealed.Destroy()
	if err != nil {
		return err
	}
	if err := b.EnsureRootDir(b.P.StateDir, 0o755); err != nil {
		return err
	}
	if err := b.WriteRoot(box.GatewayFingerprintFile(b.P), box.GatewayFingerprint(hexed), 0o600); err != nil {
		return err
	}
	path := filepath.Join(dev.Home, box.GatewayCredentialsFile)
	others, err := personsCredentials(home, path)
	if err != nil {
		return fmt.Errorf("%w. abox did not write the git gateway's secret in it. Remove the lines it no longer needs", err)
	}
	defer secret.Wipe(others)
	data := box.GatewayStoreWith(others, dev.User, hexed)
	defer secret.Wipe(data)
	if err := home.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	b.Info("made the git gateway's secret: sealed for %s and in %s", box.GatewayUnit, path)
	return nil
}
