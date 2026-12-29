package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path/filepath"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Load reads the proxy's configuration and credentials; a secret with a missing credential is logged and left out.
func Load(files sys.FS, p box.Paths, credDir, runDir string, uids []uint32, logw io.Writer) (Config, error) {
	if credDir == "" {
		return Config{}, errors.New("$CREDENTIALS_DIRECTORY is not set. The secrets proxy runs only in its unit (abox-secrets-proxy.service)")
	}
	data, err := files.ReadFile(box.ProxyBindingsFile(p))
	if err != nil {
		return Config{}, err
	}
	bindings, err := box.ParseBindings(data)
	if err != nil {
		return Config{}, err
	}
	certPEM, err := files.ReadFile(box.ProxyCAFile(p))
	if err != nil {
		return Config{}, err
	}
	cert, err := box.ParseProxyCA(certPEM)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", box.ProxyCAFile(p), err)
	}
	keyText, err := sys.ReadCredentialText(files, filepath.Join(credDir, box.SecretsCAKey))
	if err != nil {
		return Config{}, fmt.Errorf("the unit has no %s credential", box.SecretsCAKey)
	}
	key, err := secret.ParseECKey(keyText)
	keyText.Destroy()
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", box.SecretsCAKey, err)
	}
	values := map[string]secret.Secret{}
	for _, b := range bindings.Bindings {
		v, err := sys.ReadCredential(files, filepath.Join(credDir, b.Credential))
		if err != nil {
			fmt.Fprintf(logw, "%s %s is not loaded into the proxy. Run sudo abox doctor to check it\n", b.Repo, b.Name)
			continue
		}
		values[b.Credential] = v
	}
	return Config{
		Bindings: bindings, Values: values, CACert: cert, CAKey: key, UIDs: uids, Log: logw, Requests: requestsIn(files, runDir, time.Now).add,
		Owner: func(client, server netip.AddrPort) (uint32, error) { return sys.TCPOwner(files, client, server) },
	}, nil
}

// Run serves cfg on the listener systemd hands its unit (box.SecretsProxySocketUnit's 127.0.0.1:SecretsProxyPort) until
// ctx ends. Without that listener it does not start: it never binds the port itself.
func Run(ctx context.Context, cfg Config) error {
	s, err := New(cfg)
	if err != nil {
		return err
	}
	ln, err := sys.SocketService{Service: box.SecretsProxyUnit, Socket: box.SecretsProxySocketUnit, Addr: box.SecretsProxyAddr()}.Listener()
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	fmt.Fprintf(cfg.Log, "secrets proxy: %d secret(s) for %d host name(s), on %s\n", len(cfg.Values), len(box.PermittedDomains(hostsOf(cfg.Bindings))), ln.Addr())
	err = s.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func hostsOf(b box.ProxyBindings) []string {
	var out []string
	for _, x := range b.Bindings {
		out = append(out, x.Hosts...)
	}
	return out
}
