package remote

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/sys"
)

// Reach is whether a box answers on its SSH address now.
type Reach int

const (
	// ReachUnknown: ssh goes to the box through another program or host, so only a login could tell.
	ReachUnknown Reach = iota
	ReachYes
	ReachNo
)

// reachWait bounds each step of the check: ssh's own reading of its configuration, then the server's first line.
const reachWait = 2 * time.Second

// ReachAll asks every box at once. It logs in nowhere, so no key agent, password or sudo question can come up.
func ReachAll(ctx context.Context, s sys.Session, boxes []Box) map[string]Reach {
	found := make([]Reach, len(boxes))
	var all sync.WaitGroup
	for i, box := range boxes {
		all.Go(func() { found[i] = ReachOf(ctx, s, box) })
	}
	all.Wait()
	out := make(map[string]Reach, len(boxes))
	for i, box := range boxes {
		out[box.Name] = found[i]
	}
	return out
}

// ReachOf asks one box, as ReachAll.
func ReachOf(ctx context.Context, s sys.Session, box Box) Reach {
	addr, direct := sshAddress(ctx, s, box)
	if !direct {
		return ReachUnknown
	}
	ctx, cancel := context.WithTimeout(ctx, reachWait)
	defer cancel()
	if line, err := s.Net.Hello(ctx, addr); err != nil || !strings.HasPrefix(line, "SSH-") {
		return ReachNo
	}
	return ReachYes
}

// sshAddress is where ssh would connect for box; false when that is not known, or is not the box itself.
func sshAddress(ctx context.Context, s sys.Session, box Box) (addr string, direct bool) {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return "", false
	}
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: append([]string{"-G"}, dest.Args()...), Timeout: reachWait})
	if err != nil || !res.OK() {
		return "", false
	}
	return addressOf(res.Stdout)
}

// addressOf reads `ssh -G`: where ssh would connect, and false when it would go through a command or another host.
func addressOf(config []byte) (addr string, direct bool) {
	var host, port string
	for lines := bufio.NewScanner(bytes.NewReader(config)); lines.Scan(); {
		key, value, _ := strings.Cut(lines.Text(), " ")
		switch key {
		case "hostname":
			host = value
		case "port":
			port = value
		case "proxycommand", "proxyjump":
			if value != "none" {
				return "", false
			}
		}
	}
	return net.JoinHostPort(host, port), host != "" && port != ""
}
