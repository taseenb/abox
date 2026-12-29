package webcmd

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/remote"
)

// web, web status and web close agree on a box without its own local port.
func TestOneLocalPortForABoxWithoutItsOwn(t *testing.T) {
	if got := localPort(remote.Box{Name: "prod"}); got != remote.FirstWebPort {
		t.Fatalf("no port of its own: %d", got)
	}
	if got := localPort(remote.Box{Name: "prod", WebPort: 50001}); got != 50001 {
		t.Fatalf("its own: %d", got)
	}
}
