package gateway

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Load reads the gateway's configuration in its unit: the person's account from the environment, the secret from the
// unit's credentials, the configured repositories from the deployed configuration (read again on each request), the
// repository host's socket (found again on each call) and the audit file in the box's log folder.
func Load(files sys.FS, p box.Paths, getenv func(string) string, logw io.Writer) (Config, error) {
	user := getenv(box.GatewayDevUserEnv)
	uid, err := strconv.ParseUint(getenv(box.GatewayDevUIDEnv), 10, 32)
	if user == "" || err != nil {
		return Config{}, fmt.Errorf("no person's account in $%s and $%s. The gateway runs only in its unit, %s", box.GatewayDevUserEnv, box.GatewayDevUIDEnv, box.GatewayUnit)
	}
	credDir := getenv("CREDENTIALS_DIRECTORY")
	if credDir == "" {
		return Config{}, fmt.Errorf("$CREDENTIALS_DIRECTORY is not set. The gateway runs only in its unit, %s", box.GatewayUnit)
	}
	sec, err := sys.ReadCredential(files, filepath.Join(credDir, box.GatewaySecretCredential))
	if err != nil {
		return Config{}, fmt.Errorf("%s has no %s credential. Run sudo abox doctor to check it", box.GatewayUnit, box.GatewaySecretCredential)
	}
	sec = sec.TrimNewlines()
	if sec.IsEmpty() {
		return Config{}, fmt.Errorf("%s's %s credential is empty. Run sudo abox doctor to check it", box.GatewayUnit, box.GatewaySecretCredential)
	}
	config := getenv("ABOX_AGENTD_CONFIG")
	if config == "" {
		config = p.ConfigDeployed
	}
	return Config{
		DevUser: user, DevUID: uint32(uid), Secret: sec,
		Repos: func() ([]string, error) { return DeployedRepos(files, config) },
		Host:  BoxHost(func() (*sys.RepoHost, error) { return sys.RepoHostOf(files, p.Root) }),
		Owner: func(client, server netip.AddrPort) (uint32, error) { return sys.TCPOwner(files, client, server) },
		Audit: &appender{files: files, path: box.GatewayAuditFile(p)},
		Log:   logw,
	}, nil
}

// DeployedRepos answers the slugs of the repositories in the deployed configuration at path (every project member is
// one of them).
func DeployedRepos(files sys.FS, path string) ([]string, error) {
	data, err := files.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return box.ConfigFrom(doc).RepoSlugs(), nil
}

// Run serves cfg on the listener systemd hands its unit (box.GatewaySocketUnit's 127.0.0.1:GatewayPort) until ctx
// ends. Without that listener it does not start: it never binds the port itself.
func Run(ctx context.Context, cfg Config) error {
	s, err := New(cfg)
	if err != nil {
		return err
	}
	ln, err := sys.SocketService{Service: box.GatewayUnit, Socket: box.GatewaySocketUnit, Addr: box.GatewayAddr()}.Listener()
	if err != nil {
		return err
	}
	return serveOn(ctx, s, cfg, ln)
}

// serveOn serves s on ln until ctx ends.
func serveOn(ctx context.Context, s *Server, cfg Config, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	repos, _ := cfg.Repos()
	s.logf("git gateway: %d configured repositories, on %s", len(repos), ln.Addr())
	err := s.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// appender adds each audit line to the file in one write (0640, created when missing).
type appender struct {
	files sys.FS
	path  string
}

func (a *appender) Write(line []byte) (int, error) {
	if _, err := a.files.AppendFile(a.path, line, 0o640); err != nil {
		return 0, err
	}
	return len(line), nil
}

// BoxHost is the box's repository host, of finding its socket on each call (an extension added or replaced while the
// gateway runs); gateway serve's of says a missing one in the catalog's words (apply.RepoHostOf).
func BoxHost(of func() (*sys.RepoHost, error)) Host { return &boxHost{of: of} }

type boxHost struct {
	of func() (*sys.RepoHost, error)
}

func (b *boxHost) host() (*sys.RepoHost, error) {
	if b.of == nil {
		return nil, sys.ErrNoRepoHost
	}
	return b.of()
}

func (b *boxHost) RemoteURL(ctx context.Context, slug string) (string, error) {
	h, err := b.host()
	if err != nil {
		return "", err
	}
	return h.RemoteURL(ctx, slug)
}

func (b *boxHost) Credential(ctx context.Context, slug, use string, renew bool) (sys.GitCredential, error) {
	h, err := b.host()
	if err != nil {
		return sys.GitCredential{}, err
	}
	return h.Credential(ctx, slug, use, renew)
}

func (b *boxHost) Repo(ctx context.Context, slug string) (sys.RepoState, error) {
	h, err := b.host()
	if err != nil {
		return sys.RepoState{}, err
	}
	return h.Repo(ctx, slug)
}

func (b *boxHost) OpenChange(ctx context.Context, slug, head, base, title, body string) (string, error) {
	h, err := b.host()
	if err != nil {
		return "", err
	}
	return h.OpenChange(ctx, slug, head, base, title, body)
}

func (b *boxHost) OpenChangeFor(ctx context.Context, slug, head string) (string, error) {
	h, err := b.host()
	if err != nil {
		return "", err
	}
	return h.OpenChangeFor(ctx, slug, head)
}

func (b *boxHost) Access(ctx context.Context, slug string, change bool) (sys.RepoAccess, error) {
	h, err := b.host()
	if err != nil {
		return sys.RepoAccess{}, err
	}
	return h.Access(ctx, slug, change)
}
