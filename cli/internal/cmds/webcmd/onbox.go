package webcmd

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/taseenb/abox/cli/internal/testhooks"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// GrantTTL is how long a login link works; runner/src/web/auth.ts holds the other half of this contract.
const GrantTTL = 300 * time.Second

type onBox struct {
	e *cli.Env
	p box.Paths
}

func newOnBox(ctx context.Context, e *cli.Env) (*onBox, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	return &onBox{e: e, p: p}, nil
}

func (b *onBox) unit() string      { return filepath.Join(b.p.Systemd, box.WebUnit) }
func (b *onBox) grantsDir() string { return filepath.Join(b.p.Etc, "web", "grants") }
func (b *onBox) test() bool        { return testhooks.Test(b.e.Getenv) }

func (b *onBox) unitInstalled() bool {
	info, err := b.e.FS.Stat(b.unit())
	return err == nil && info.Mode().IsRegular()
}

func (b *onBox) requireUnit() error {
	if !b.unitInstalled() {
		return fmt.Errorf("%s is not installed. Run sudo abox doctor --fix", box.WebUnit)
	}
	return nil
}

// port: the web unit's Environment=ABOX_WEB_PORT, else this process's ABOX_WEB_PORT or 49381.
func (b *onBox) port() int {
	vars := map[string]string{}
	for _, data := range box.UnitFiles(b.e.FS, b.unit()) {
		box.UnitEnvironment(vars, data)
	}
	if port, ok := box.WebPort(vars); ok {
		return port
	}
	return b.p.WebPort
}

func (b *onBox) instance() (*box.Instance, bool) {
	data, err := b.e.FS.ReadFile(b.p.Instance)
	if err != nil {
		return nil, false
	}
	in, err := box.ReadInstance(data)
	return in, err == nil
}

func (b *onBox) enabledChoice() bool {
	in, ok := b.instance()
	return !ok || in.WebEnabled()
}

func (b *onBox) health(ctx context.Context, port int) (bool, string) {
	return sys.WebHealth(ctx, b.e.Web(), port)
}

func boxStatus(ctx context.Context, e *cli.Env) (Status, error) {
	b, err := newOnBox(ctx, e)
	if err != nil {
		return Status{}, err
	}
	active := sys.SystemctlWord(ctx, b.e.Runner, "is-active", box.WebUnit)
	enabled := sys.SystemctlWord(ctx, b.e.Runner, "is-enabled", box.WebUnit)
	if active == "" {
		active = "unknown"
	}
	if enabled == "" {
		enabled = "unknown"
	}
	port := b.port()
	listening, version := b.health(ctx, port)
	st := Status{
		Installed:     b.unitInstalled(),
		EnabledChoice: b.enabledChoice(),
		Active:        active,
		Enabled:       enabled,
		Port:          port,
		Listening:     listening,
	}
	if version != "" {
		st.Version = &version
	}
	return st, nil
}

func boxSwitch(ctx context.Context, e *cli.Env, on bool) (Switched, error) {
	b, err := newOnBox(ctx, e)
	if err != nil {
		return Switched{}, err
	}
	if err := b.requireUnit(); err != nil {
		return Switched{}, err
	}
	if err := b.recordChoice(on); err != nil {
		return Switched{}, err
	}
	if !on {
		// the socket holding the port goes too, first; on, the server's Also= and Requires= bring it back
		if sys.Systemctl(ctx, b.e.Runner, "disable", "--now", box.WebSocketUnit, box.WebUnit) != nil {
			return Switched{}, fmt.Errorf("could not stop %s", box.WebUnit)
		}
		return Switched{OK: true, Enabled: false}, nil
	}
	if sys.Systemctl(ctx, b.e.Runner, "enable", box.WebUnit) != nil {
		return Switched{}, fmt.Errorf("could not start %s. See sudo journalctl -u %s", box.WebUnit, box.WebUnit)
	}
	running := sys.Systemctl(ctx, b.e.Runner, "is-active", "--quiet", box.WebUnit) == nil
	if sys.Systemctl(ctx, b.e.Runner, "start", box.WebUnit) != nil {
		return Switched{}, fmt.Errorf("could not start %s. See sudo journalctl -u %s", box.WebUnit, box.WebUnit)
	}
	if !running {
		// recorded with what the box holds now, or the next apply would restart it again
		apply.New(ctx, e.Session, b.p, e.IsRoot != nil && e.IsRoot()).RecordCoreUnit(box.WebUnit)
	}
	port := b.port()
	if !b.waitForHealth(ctx, port, 20*time.Second) {
		e.Warnf("%s is not answering on 127.0.0.1:%d yet. Run sudo abox doctor", box.WebUnit, port)
	}
	return Switched{OK: true, Enabled: true}, nil
}

func (b *onBox) waitForHealth(ctx context.Context, port int, limit time.Duration) bool {
	return sys.WaitWebHealth(ctx, b.e.Web(), port, limit)
}

func (b *onBox) recordChoice(on bool) error {
	inst := &sys.InstanceFile{FS: b.e.FS, Path: b.p.Instance, Owners: b.e.IsRoot != nil && b.e.IsRoot()}
	return inst.Edit(func(in *box.Instance) error { in.SetWebEnabled(on); return nil })
}

// Link is sudo abox web's login link. The JSON's tunnel and url have the box's own port on both sides: a client checks
// url against the box's port (remote.ParseLoginLink). The human text puts the computer's side on remote.FirstWebPort,
// above a box's own ports (box.PortBlockFirst to box.PortBlockLast), which a VM on the person's computer forwards to
// its 127.0.0.1.
type Link struct {
	Tunnel    string `json:"tunnel"`
	URL       string `json:"url"`
	ExpiresAt string `json:"expires_at"`

	host, localTunnel, localURL string
}

func (l Link) Human(w io.Writer, _ *render.Renderer) {
	fmt.Fprint(w, "abox web: this box's web UI, through an SSH tunnel.\n\n")
	fmt.Fprintf(w, "1. On your computer, open the tunnel (use the name you reach this box by in place of %s):\n", l.host)
	fmt.Fprintf(w, "  %s\n", l.localTunnel)
	fmt.Fprint(w, "2. In a browser on your computer, open this link. It works once and for 5 minutes:\n")
	fmt.Fprintf(w, "  %s\n", l.localURL)
	fmt.Fprint(w, "\nThe link carries its secret after the #, so it is never sent to the server or logged. Run this command again for a new one.\n")
}

var grantName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// The token is printed once, never stored in clear: the grant file is named by its SHA-256 (auth.ts reads it).
func boxLink(ctx context.Context, e *cli.Env, open string) (Link, error) {
	if err := e.Require(cli.NeedRoot|cli.NeedInstalled, "web"); err != nil {
		return Link{}, err
	}
	b, err := newOnBox(ctx, e)
	if err != nil {
		return Link{}, err
	}
	if err := b.requireUnit(); err != nil {
		return Link{}, err
	}
	if !b.enabledChoice() {
		return Link{}, errors.New("the web UI is turned off. Run sudo abox web enable")
	}
	dir := b.grantsDir()
	if info, err := e.FS.Stat(dir); err != nil || !info.IsDir() {
		return Link{}, fmt.Errorf("%s is missing. Run sudo abox doctor --fix", dir)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Link{}, fmt.Errorf("no randomness for a login link: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	now := e.Now()
	exp := now.Unix() + int64(GrantTTL/time.Second)
	by := e.Getenv("SUDO_USER")
	if by == "" {
		by = b.whoami(ctx)
	}
	b.pruneGrants(now.Unix())
	if err := b.writeGrant(ctx, filepath.Join(dir, hex.EncodeToString(sum[:])), exp, now, by); err != nil {
		return Link{}, err
	}

	port := b.port()
	user := e.Getenv("SUDO_USER")
	if user == "" {
		user = "admin"
		if in, ok := b.instance(); ok && in.Admin.Name != "" {
			user = in.Admin.Name
		}
	}
	host := b.hostname(ctx)
	if sys.Systemctl(ctx, b.e.Runner, "is-active", "--quiet", box.WebUnit) != nil {
		e.Warnf("%s is not running, so the link will not open yet. Run sudo abox web enable, or sudo abox doctor --fix", box.WebUnit)
	}
	tunnel := func(local int) string { return fmt.Sprintf("ssh -N -L %d:127.0.0.1:%d %s@%s", local, port, user, host) }
	url := func(local int) string {
		return fmt.Sprintf("http://127.0.0.1:%d/#grant=%s%s", local, token, toPart(open))
	}
	return Link{
		Tunnel:      tunnel(port),
		URL:         url(port),
		ExpiresAt:   time.Unix(exp, 0).UTC().Format("2006-01-02T15:04:05Z"),
		host:        host,
		localTunnel: tunnel(remote.FirstWebPort),
		localURL:    url(remote.FirstWebPort),
	}, nil
}

func (b *onBox) whoami(ctx context.Context) string {
	if res, err := b.e.Runner.Run(ctx, sys.Cmd{Name: "id", Args: []string{"-un"}, Timeout: sys.TimeoutQuick}); err == nil && res.OK() {
		if name := strings.TrimSpace(string(res.Stdout)); name != "" {
			return name
		}
	}
	return "root"
}

func (b *onBox) hostname(ctx context.Context) string {
	for _, args := range [][]string{{"-f"}, nil} {
		if res, err := b.e.Runner.Run(ctx, sys.Cmd{Name: "hostname", Args: args, Timeout: sys.TimeoutQuick}); err == nil && res.OK() {
			return strings.TrimRight(string(res.Stdout), "\n")
		}
	}
	return "this-box"
}

// pruneGrants removes expired grants and non-grants, except dotfiles (a grant another mint is writing) and directories.
func (b *onBox) pruneGrants(now int64) {
	dir := b.grantsDir()
	entries, err := b.e.FS.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if info, err := b.e.FS.Lstat(path); err == nil && info.IsDir() {
			continue
		}
		if grantName.MatchString(entry.Name()) {
			if exp, ok := grantExp(b.e.FS, path); ok && exp >= now {
				continue
			}
		}
		if err := b.e.FS.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			b.e.Warnf("could not remove %s: %v", path, err)
		}
	}
}

func grantExp(fsys sys.FS, path string) (int64, bool) {
	data, err := fsys.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var g struct {
		Exp any `json:"exp"`
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if dec.Decode(&g) != nil {
		return 0, false
	}
	var text string
	switch x := g.Exp.(type) {
	case json.Number:
		text = x.String()
	case string:
		text = x
	default:
		return 0, false
	}
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	return n, err == nil
}

// writeGrant writes {exp, at, by} atomically, 0640, root and the service account's group.
func (b *onBox) writeGrant(ctx context.Context, path string, exp int64, now time.Time, by string) error {
	doc := box.NewObject()
	doc.Set("exp", json.Number(strconv.FormatInt(exp, 10)))
	doc.Set("at", now.UTC().Format("2006-01-02T15:04:05Z"))
	doc.Set("by", by)
	data := box.FormatCompact(doc)
	if b.test() {
		return b.e.FS.WriteFile(path, data, 0o640)
	}
	gid, ok := sys.LookupGroupID(ctx, b.e.Runner, b.p.Group)
	if !ok {
		return fmt.Errorf("cannot find the group %s of the service account. Run sudo abox doctor to check the box", b.p.Group)
	}
	g, err := strconv.Atoi(gid)
	if err != nil {
		return fmt.Errorf("the group %s has no numeric id", b.p.Group)
	}
	if err := b.e.FS.WriteFileAs(path, data, 0o640, 0, g); err != nil {
		return fmt.Errorf("could not write the login grant: %w", err)
	}
	return nil
}
