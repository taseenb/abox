package hostcall

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// sandboxGrace: how much longer than the unit's own bound (RuntimeMaxSec=) the systemd-run command may take.
const sandboxGrace = 5 * time.Second

// Sandboxed is the Host's executor: as root, the call runs in a transient unit with ext.SandboxCallProfile (dynamic
// account, tree read-only, no network), request and answer through systemd-run --pipe; other callers run it Direct.
type Sandboxed struct {
	Runner sys.Runner
	Euid   func() int
	// Sandbox: what the unit hides and keeps (root only); nil: the profile's fixed paths
	Sandbox func() ext.CallSandbox
	// Own: the box's addresses a networked call is denied; ownAddresses when nil
	Own func() []string
}

func (s Sandboxed) Exec(ctx context.Context, c Call, cmd sys.Cmd) (sys.Result, error) {
	euid := os.Geteuid
	if s.Euid != nil {
		euid = s.Euid
	}
	if euid() != 0 {
		return Direct{s.Runner}.Exec(ctx, c, cmd)
	}
	var box ext.CallSandbox
	if s.Sandbox != nil {
		box = s.Sandbox()
	}
	box.Network = c.Network
	if c.Network {
		own := s.Own
		if own == nil {
			own = ownAddresses
		}
		box.Deny = own()
		// a name server that is the box itself stays denied: the allow would open every service on that address
		box.Resolvers = slices.DeleteFunc(slices.Clone(box.Resolvers), func(r string) bool {
			return slices.Contains(box.Deny, r+"/32") || slices.Contains(box.Deny, r+"/128")
		})
	}
	return s.Runner.Run(ctx, sandboxCmd(c, cmd, box))
}

// sandboxCmd: cmd as a systemd-run command. Environment by --setenv (no secret is in a call's environment), TMPDIR the
// private /tmp; systemd expands $ ($$ is one $).
func sandboxCmd(c Call, cmd sys.Cmd, box ext.CallSandbox) sys.Cmd {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	unit := fmt.Sprintf("abox-call-%s_%s-%s", c.Ext, c.Export, hex.EncodeToString(rnd[:]))
	env := slices.DeleteFunc(slices.Clone(cmd.Env), func(kv string) bool { return strings.HasPrefix(kv, "TMPDIR=") })
	if box.Network {
		env = append(env, ext.CallLoopbackEnv+"="+ext.CallLoopback)
	}
	words := append([]string{cmd.Name}, cmd.Args...)
	for i := 1; i < len(words); i++ {
		words[i] = strings.ReplaceAll(words[i], "$", "$$")
	}
	props := ext.SandboxCallProfile(int(math.Ceil(cmd.Timeout.Seconds())), box)
	if cmd.Dir != "" {
		props = append(props, "WorkingDirectory="+cmd.Dir)
	}
	return sys.Cmd{Name: "systemd-run", Args: sys.TransientArgs(sys.Transient{Unit: unit, Properties: props,
		Setenv: append(env, "TMPDIR=/tmp"), Exec: words}), Env: []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"},
		EmptyEnv: true, Stdin: cmd.Stdin, Stdout: cmd.Stdout, Stderr: cmd.Stderr, Timeout: cmd.Timeout + sandboxGrace,
		NewProcessGroup: true}
}

// ownAddresses: the box's interface addresses as /32 and /128, loopback and link-local left out (already denied).
// 127.0.0.2, the call's own server, is loopback: it stays allowed, and with it every wildcard-bound socket
// (docs/security-extensions.md).
func ownAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() || n.IP.IsMulticast() {
			continue
		}
		bits := "/128"
		if n.IP.To4() != nil {
			bits = "/32"
		}
		if p := n.IP.String() + bits; !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
