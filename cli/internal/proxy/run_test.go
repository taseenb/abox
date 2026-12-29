package proxy

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Run without systemd's socket refuses to start: it never binds the port itself.
func TestRunRefusesWithoutTheSocket(t *testing.T) {
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	var cfg Config
	newRig(t, func(c *Config) { cfg = *c })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Run(ctx, cfg); err == nil || !strings.Contains(err.Error(), "handed this process no socket") {
		t.Errorf("Run without a socket: %v", err)
	}
}
