// Package contracttest is a fake repo-host@1 provider of the routes the chassis reads (RepoHostFake) on a Unix socket,
// a client that dials one, and the registry folder the tests point the engine at. Only tests import it (the layering
// guard enforces it).
package contracttest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/contract"
)

// Registry: the release's contracts folder, which a test points the engine's registry at.
func Registry(t testing.TB) string {
	t.Helper()
	dir, err := RegistryDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// RegistryDir is Registry for a test package's init, found from the working directory (go.mod above it).
func RegistryDir() (string, error) {
	module, err := moduleDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(module), contract.RegistryDir), nil
}

func moduleDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("contracttest: no go.mod above %s", dir)
		}
		dir = parent
	}
}

// ShortDir: a socket folder (a macOS Unix socket path holds 103 bytes, which t.TempDir() can exceed).
func ShortDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "abx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Server is a handler served on a Unix socket.
type Server struct {
	Socket string
	srv    *http.Server
}

// Serve serves h on the Unix socket (its folder exists) until Close or the test's end.
func Serve(t testing.TB, socket string, h http.Handler) *Server {
	t.Helper()
	if len(socket) > 100 {
		t.Fatalf("contracttest: %s is %d bytes: a Unix socket's path holds 103 at most on macOS (ShortDir)", socket, len(socket))
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("contracttest: %v", err)
	}
	s := &Server{Socket: socket, srv: &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}}
	go func() { _ = s.srv.Serve(ln) }()
	t.Cleanup(s.Close)
	return s
}

// Close stops the server and removes its socket (provider down); Serve on the same path brings it back.
func (s *Server) Close() { _ = s.srv.Close() }

// Client sends every request to the Unix socket, a new connection each (the URL's host is ignored).
func Client(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: true,
	}}
}
