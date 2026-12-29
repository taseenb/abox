package remote

import (
	"context"
	"net"
	"slices"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Places are where a box can be, as the registry's place says it.
var Places = []string{sys.WhereHere, sys.WhereNetwork, sys.WhereCloud}

// PlaceOf is where a box is: what its person said, else by the address that ssh would connect to. Empty: nobody knows,
// as of a box that ssh reaches through another host.
func PlaceOf(ctx context.Context, s sys.Session, box Box) string {
	if slices.Contains(Places, box.Place) {
		return box.Place
	}
	addr, direct := sshAddress(ctx, s, box)
	if !direct {
		return ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return s.Net.Where(ctx, host)
}
