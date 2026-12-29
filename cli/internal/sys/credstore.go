package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
)

// Credstore is the box's sealed credentials (/etc/credstore.encrypted), each sealed by `systemd-creds encrypt` from
// standard input (never an argument or a file of ours). Only a unit start or a transient probe unit decrypts one.
type Credstore struct {
	Ctx    context.Context
	Runner Runner
	FS     FS
	Getenv func(string) string
	Paths  box.Paths
	Err    io.Writer
	Root   bool
	// Manifest: the instance manifest the store records in (nil: the one at Paths.Instance, root's when Root)
	Manifest *InstanceFile

	staged map[string]string
}

func (c *Credstore) ctx() context.Context {
	if c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

func (c *Credstore) File(name string) string {
	return filepath.Join(c.Paths.Credstore, box.CredentialFile(name))
}

// Has: when the store cannot be searched (an unprivileged caller), the manifest answers.
func (c *Credstore) Has(name string) bool {
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		return false
	}
	info, err := c.FS.Stat(c.File(name))
	if err == nil {
		return info.Mode().IsRegular() && info.Size() > 0
	}
	if !errors.Is(err, fs.ErrPermission) {
		return false
	}
	in, err := box.LoadInstance(c.FS, c.Paths.Instance)
	return err == nil && in.Sealed(name)
}

func (c *Credstore) KeyMode() string {
	if mode := c.Getenv("SECRET_KEY_MODE"); mode != "" {
		return mode
	}
	if res, err := c.Runner.Run(c.ctx(), Cmd{Name: "systemd-creds", Args: []string{"has-tpm2"}, Quiet: true}); err == nil && res.OK() {
		return "tpm2"
	}
	return "host"
}

func (c *Credstore) ensureDir() error {
	if _, err := c.FS.Lstat(c.Paths.Credstore); err == nil {
		return nil
	}
	return c.FS.EnsureDir(c.Paths.Credstore, 0o700)
}

// sealTo runs under umask 077, so nothing it writes is ever readable by others.
func (c *Credstore) sealTo(name string, value secret.Secret, dest, mode string) error {
	var stderr io.Writer = c.Err
	notice := &dropLines{w: c.Err, drop: unencryptedNotice}
	if c.Err != nil && strings.Contains(mode, "host") {
		stderr = notice // said once, by the doctor's "credential sealing" line, not at every seal
	}
	old := syscall.Umask(0o077)
	res, err := c.Runner.Run(c.ctx(), Cmd{
		Name:   "systemd-creds",
		Args:   []string{"encrypt", "--name=" + name, "--with-key=" + mode, "-", dest},
		Stdin:  value.Reader(),
		Stdout: io.Discard,
		Stderr: stderr,
		// a TPM that does not answer must not hold the install: the step that seals names its bound
		Timeout: TimeoutCaptured,
	})
	syscall.Umask(old)
	if stderr == notice {
		notice.flush()
	}
	if err != nil {
		return err
	}
	if !res.OK() {
		return fmt.Errorf("systemd-creds exited %d", res.ExitCode)
	}
	return c.FS.Chmod(dest, 0o600)
}

const unencryptedNotice = "is not located on encrypted media, using anyway"

type dropLines struct {
	w    io.Writer
	drop string
	buf  []byte
}

func (d *dropLines) Write(p []byte) (int, error) {
	d.buf = append(d.buf, p...)
	for {
		i := bytes.IndexByte(d.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		d.pass(d.buf[:i+1])
		d.buf = d.buf[i+1:]
	}
}

func (d *dropLines) flush() {
	if len(d.buf) > 0 {
		d.pass(d.buf)
		d.buf = nil
	}
}

func (d *dropLines) pass(line []byte) {
	if !bytes.Contains(line, []byte(d.drop)) {
		_, _ = d.w.Write(line)
	}
}

func (c *Credstore) newTemp(prefix string) (string, error) {
	if err := c.ensureDir(); err != nil {
		return "", err
	}
	tmp, err := c.FS.CreateTemp(c.Paths.Credstore, prefix+".*")
	if err != nil {
		return "", err
	}
	if err := c.FS.Chmod(tmp, 0o600); err != nil {
		_ = c.FS.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// Seal seals value as name.
func (c *Credstore) Seal(name string, value secret.Secret) error {
	return c.seal(name, value, c.KeyMode())
}

// SealLikeTheBox seals value as name with the key mode the box's credentials are recorded with (else KeyMode): for a
// secret abox makes by itself, such as the git gateway's, so the one recorded key mode stays true of every credential
// (a reinstall that kept credentials sealed with another key than the one it is asked for now records theirs).
func (c *Credstore) SealLikeTheBox(name string, value secret.Secret) error {
	mode := c.KeyMode()
	if in, err := box.LoadInstance(c.FS, c.Paths.Instance); err == nil {
		switch recorded := in.SecretKey(); recorded {
		case "host", "tpm2", "host+tpm2":
			mode = recorded
		}
	}
	return c.seal(name, value, mode)
}

func (c *Credstore) seal(name string, value secret.Secret, mode string) error {
	file := c.File(name)
	tmp, err := c.newTemp("." + filepath.Base(file))
	if err != nil {
		return fmt.Errorf("could not seal the %s credential: %w", name, err)
	}
	if err := c.sealTo(name, value, tmp, mode); err != nil {
		_ = c.FS.Remove(tmp)
		return fmt.Errorf("could not seal the %s credential (systemd-creds --with-key=%s)", name, mode)
	}
	if err := c.FS.Rename(tmp, file); err != nil {
		_ = c.FS.Remove(tmp)
		return fmt.Errorf("could not seal the %s credential: %w", name, err)
	}
	return c.manifest().Edit(func(in *box.Instance) error {
		in.SetSecretKey(mode)
		in.AddSecret(name, file, box.ProvenanceCreated)
		return nil
	})
}

// Stage seals into a staging file beside the live credential, which stays live until Commit; Commit records the key
// mode, so a replacement that failed its probe leaves the manifest describing the live seal.
func (c *Credstore) Stage(name, prefix string, value secret.Secret) (string, error) {
	mode := c.KeyMode()
	staged, err := c.newTemp(prefix)
	if err != nil {
		return "", fmt.Errorf("could not seal the %s credential: %w", name, err)
	}
	if err := c.sealTo(name, value, staged, mode); err != nil {
		_ = c.FS.Remove(staged)
		return "", fmt.Errorf("could not seal the %s credential", name)
	}
	if c.staged == nil {
		c.staged = map[string]string{}
	}
	c.staged[staged] = mode
	return staged, nil
}

func (c *Credstore) Commit(name, staged string) error {
	mode, known := c.staged[staged]
	delete(c.staged, staged)
	file := c.File(name)
	if err := c.FS.Rename(staged, file); err != nil {
		_ = c.FS.Remove(staged)
		return fmt.Errorf("could not replace the %s credential: %w", name, err)
	}
	if err := c.FS.Chmod(file, 0o600); err != nil {
		return err
	}
	return c.manifest().Edit(func(in *box.Instance) error {
		if known {
			in.SetSecretKey(mode)
		}
		in.AddSecret(name, file, box.ProvenanceCreated)
		return nil
	})
}

func (c *Credstore) Discard(staged string) {
	delete(c.staged, staged)
	_ = c.FS.Remove(staged)
}

func (c *Credstore) Remove(name string) error {
	if err := c.FS.Remove(c.File(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return c.manifest().Edit(func(in *box.Instance) error {
		in.RemoveSecret(name)
		return nil
	})
}

// Restore puts the sealed file src (an archive's) in the store as name's, at 0600; the caller records it.
func (c *Credstore) Restore(name, src string) error {
	data, err := c.FS.ReadFile(src)
	if err != nil {
		return err
	}
	file := c.File(name)
	tmp, err := c.newTemp("." + filepath.Base(file))
	if err != nil {
		return err
	}
	if err := c.FS.WriteFile(tmp, data, 0o600); err != nil {
		_ = c.FS.Remove(tmp)
		return err
	}
	if err := c.FS.Rename(tmp, file); err != nil {
		_ = c.FS.Remove(tmp)
		return err
	}
	return nil
}

// retained is what the last uninstall kept, or nil.
func (c *Credstore) retained() *box.Retained {
	data, err := c.FS.ReadFile(c.Paths.Retained)
	if err != nil {
		return nil
	}
	r, err := box.ReadRetained(data)
	if err != nil {
		return nil
	}
	return r
}

// RecordRetained records each kept credential still sealed, or the next uninstall and --purge-retained would miss it.
func (c *Credstore) RecordRetained() error {
	r := c.retained()
	if r == nil {
		return nil
	}
	for _, name := range r.Credentials {
		if name == "" || strings.ContainsAny(name, "/\\") || !c.Has(name) {
			continue
		}
		if err := c.RecordExisting(name); err != nil {
			return err
		}
	}
	return nil
}

// RecordExisting records a sealed credential that survived an earlier install, or no uninstall could remove it.
// retained.json remembers which credentials abox created; anything else is pre-existing and never removed.
func (c *Credstore) RecordExisting(name string) error {
	provenance := box.ProvenancePreExisting
	key := ""
	if r := c.retained(); r != nil && slices.Contains(r.Credentials, name) {
		provenance = box.ProvenanceCreated
		key = r.CredentialKey
	} else if in, err := box.LoadInstance(c.FS, c.Paths.Instance); err == nil {
		switch p := in.SecretProvenance(name); p {
		case box.ProvenanceCreated, box.ProvenanceAdopted:
			provenance = p
		}
	}
	return c.manifest().Edit(func(in *box.Instance) error {
		in.AddSecret(name, c.File(name), provenance)
		if key != "" && in.SecretKey() == "" {
			in.SetSecretKey(key)
		}
		return nil
	})
}

// manifest is the instance manifest the store records its credentials in (Manifest, or the store's own).
func (c *Credstore) manifest() *InstanceFile {
	if c.Manifest != nil {
		return c.Manifest
	}
	return &InstanceFile{FS: c.FS, Path: c.Paths.Instance, Owners: c.Root}
}

func (c *Credstore) Sealed() []string {
	var out []string
	_, probe := c.FS.Lstat(filepath.Join(c.Paths.Credstore, ".abox-search-probe"))
	if errors.Is(probe, fs.ErrPermission) {
		var names []string
		if in, err := box.LoadInstance(c.FS, c.Paths.Instance); err == nil {
			names = in.SealedNames()
		}
		for _, name := range names {
			if box.ValidProviderCredential(name) {
				out = append(out, name)
			}
		}
		return out
	}
	entries, _ := c.FS.ReadDir(c.Paths.Credstore)
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutPrefix(strings.TrimSuffix(name, ".cred"), "abox-provider-")
		if !ok || !strings.HasSuffix(name, ".cred") || id == "" {
			continue
		}
		if info, err := c.FS.Stat(filepath.Join(c.Paths.Credstore, name)); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			out = append(out, "provider_"+id)
		}
	}
	return out
}

// Clone is a copy of the store that shares nothing with it (Box.Clone): its staged files are its own.
func (c *Credstore) Clone() *Credstore {
	n := *c
	n.staged = maps.Clone(c.staged)
	return &n
}
