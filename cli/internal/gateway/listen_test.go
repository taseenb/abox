package gateway

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

// minimalConfig is enough for New: the tests here never send a request.
func minimalConfig() Config {
	return Config{DevUser: "dev", Secret: secret.New([]byte("not-a-real-secret")),
		Repos: func() ([]string, error) { return nil, nil }, Host: &boxHost{},
		Owner: func(_, _ netip.AddrPort) (uint32, error) { return 0, nil }}
}

// Run without systemd's socket refuses to start: it never binds the port itself.
func TestRunRefusesWithoutTheSocket(t *testing.T) {
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS"} {
		if v, ok := os.LookupEnv(name); ok {
			t.Setenv(name, v)
			_ = os.Unsetenv(name)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Run(ctx, minimalConfig()); err == nil || !strings.Contains(err.Error(), "no socket") {
		t.Errorf("Run without a socket: %v", err)
	}
}

// serveOn serves the listener it is given until the context ends.
func TestServeOnStopsWithTheContext(t *testing.T) {
	cfg := minimalConfig()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveOn(ctx, s, cfg, ln) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serveOn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serveOn did not stop")
	}
}
