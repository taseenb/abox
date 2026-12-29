package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The web UI accepts only a 127.0.0.1 or localhost Host, so each box's tunnel has its own local port (web_port).

type Ports struct{ Local, Box int }

func tunnelOptions() []string {
	return []string{"-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-o", "ConnectTimeout=15"}
}

// forward names its bind address: else `GatewayPorts yes` would expose the web UI to the whole network.
func forward(p Ports) []string {
	return []string{"-L", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", p.Local, p.Box)}
}

func tunnelArgs(dest Dest, p Ports) []string {
	args := append([]string{"-N", "-T"}, forward(p)...)
	args = append(args, tunnelOptions()...)
	return append(args, dest.Args()...)
}

func detachArgs(dest Dest, p Ports, sock, logFile string) []string {
	args := append([]string{"-f", "-N", "-T", "-M", "-S", sock, "-E", logFile}, forward(p)...)
	args = append(args, tunnelOptions()...)
	return append(args, dest.Args()...)
}

func controlArgs(dest Dest, sock, op string) []string {
	return append([]string{"-S", sock, "-O", op}, dest.Args()...)
}

// the grant of a login link, as runner/src/web/auth.ts mints it (32 random bytes, base64url)
var grantPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// ParseLoginLink checks a login link a box printed and returns its token. Only the web UI's own form is accepted
// (http, 127.0.0.1, the box's port, root path, `#grant=TOKEN`): a box must not send the browser elsewhere.
func ParseLoginLink(raw string, port int) (secret.Secret, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Host != "127.0.0.1:"+strconv.Itoa(port) ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery {
		return secret.Secret{}, errors.New("the box sent a login link that this client does not open. The link must be http://127.0.0.1:<the web port>/#grant=...")
	}
	token, ok := strings.CutPrefix(u.Fragment, "grant=")
	if !ok || !grantPattern.MatchString(token) {
		return secret.Secret{}, errors.New("the box's login link has no usable grant")
	}
	return secret.FromString(token), nil
}

func BaseURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/", port)
}

func SocketPath(getenv func(string) string, box string) (dir, sock string) {
	return controlPath(getenv, box, ".sock", controlPathLimit, 4)
}

func controlPath(getenv func(string) string, key, ext string, limit, hashBytes int) (dir, sock string) {
	user := sha256.Sum256([]byte(getenv("HOME") + "\x00" + getenv("USER")))
	name := sha256.Sum256([]byte(key))
	dirName := "abox-" + hex.EncodeToString(user[:4])
	file := hex.EncodeToString(name[:hashBytes]) + ext
	for _, base := range []string{getenv("XDG_RUNTIME_DIR"), getenv("TMPDIR"), "/tmp"} {
		if !filepath.IsAbs(base) {
			continue
		}
		dir, sock = filepath.Join(base, dirName), filepath.Join(base, dirName, file)
		if len(sock) <= limit {
			return dir, sock
		}
	}
	return filepath.Join("/tmp", dirName), filepath.Join("/tmp", dirName, file)
}

func portHolder(ctx context.Context, s sys.Session, port int) (command, pid string) {
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: "lsof", Args: []string{"-nP", "-iTCP:" + strconv.Itoa(port), "-sTCP:LISTEN", "-Fpc"}, Timeout: sys.TimeoutProcessTable})
	if err != nil || !res.OK() {
		return "", ""
	}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		switch {
		case strings.HasPrefix(line, "p") && pid == "":
			pid = line[1:]
		case strings.HasPrefix(line, "c") && command == "":
			command = line[1:]
		}
	}
	if pid == "" {
		return "", ""
	}
	if command == "" {
		command = "a process"
	}
	return command, pid
}

var masterPid = regexp.MustCompile(`Master running \(pid=(\d+)\)`)

func detachedTunnelOwner(ctx context.Context, s sys.Session, boxes []Box, pid string) string {
	for _, b := range boxes {
		dest, err := ParseDest(b.Dest)
		if err != nil {
			continue
		}
		_, sock := SocketPath(s.Getenv, b.Name)
		res, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "check"), Timeout: sys.TimeoutQuick})
		if err != nil || !res.OK() {
			continue
		}
		if m := masterPid.FindStringSubmatch(string(res.Stdout) + string(res.Stderr)); m != nil && m[1] == pid {
			return b.Name
		}
	}
	return ""
}

type Tunnel struct {
	box   Box
	dest  Dest
	proc  sys.Process
	diag  *tail
	done  chan struct{}
	res   sys.Result
	err   error
	asked bool
}

var (
	tunnelWait = 20 * time.Second
	tunnelPoll = 300 * time.Millisecond
	closeGrace = 3 * time.Second
)

func StartTunnel(ctx context.Context, s sys.Session, box Box, ports Ports) (*Tunnel, error) {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return nil, fmt.Errorf("box %s: %w", box.Name, err)
	}
	diag := &tail{}
	proc, err := s.Runner.Start(ctx, sys.Cmd{Name: sshName(s), Args: tunnelArgs(dest, ports), Stderr: io.MultiWriter(&lfWriter{w: s.Err}, diag)})
	if err != nil {
		return nil, err
	}
	t := &Tunnel{box: box, dest: dest, proc: proc, diag: diag, done: make(chan struct{})}
	go func() {
		t.res, t.err = proc.Wait()
		close(t.done)
	}()
	healthz := BaseURL(ports.Local) + "healthz"
	deadline := time.Now().Add(tunnelWait)
	for {
		select {
		case <-t.done:
			return nil, t.failure()
		default:
		}
		if status, body, err := s.Net.Get(ctx, healthz); err == nil && status == 200 && answersOK(body) {
			return t, nil
		}
		if time.Now().After(deadline) {
			t.Close()
			return nil, fmt.Errorf("the tunnel to %s is open, but the web UI does not answer through it. Run abox -b %s web status to check that the web UI is running", box.Name, box.Name)
		}
		select {
		case <-ctx.Done():
			t.Close()
			return nil, ctx.Err()
		case <-time.After(tunnelPoll):
		}
	}
}

func answersOK(body []byte) bool {
	var h struct {
		OK bool `json:"ok"`
	}
	return json.Unmarshal(body, &h) == nil && h.OK
}

func (t *Tunnel) Done() <-chan struct{} { return t.done }

func (t *Tunnel) Failure() error {
	<-t.done
	if t.asked {
		return nil
	}
	return t.failure()
}

func (t *Tunnel) failure() error {
	if t.err != nil && !errors.Is(t.err, context.Canceled) {
		return t.err
	}
	diag := string(t.diag.b)
	if strings.Contains(diag, "Address already in use") || strings.Contains(diag, "cannot listen to port") {
		return fmt.Errorf("could not open the tunnel to %s: the local port is taken (%s)", t.box.Name, lastLine(diag))
	}
	return &RemoteError{Code: t.res.ExitCode, Message: explain(t.box, t.dest, t.res.ExitCode, diag)}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

func (t *Tunnel) Close() {
	select {
	case <-t.done:
		return
	default:
	}
	t.asked = true
	_ = t.proc.Signal(syscall.SIGTERM)
	select {
	case <-t.done:
	case <-time.After(closeGrace):
		_ = t.proc.Signal(syscall.SIGKILL)
		<-t.done
	}
}

func StartDetached(ctx context.Context, s sys.Session, box Box, ports Ports) (sock string, err error) {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return "", fmt.Errorf("box %s: %w", box.Name, err)
	}
	dir, sock := SocketPath(s.Getenv, box.Name)
	if err := s.FS.EnsureDir(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot create %s for the control socket: %w", dir, err)
	}
	// A killed master leaves its socket behind; ssh then says "ControlSocket already exists, disabling multiplexing"
	// and still opens the forward, as a tunnel nobody can close: clear a socket nothing answers on, keep a live one.
	if _, err := s.FS.Stat(sock); err == nil {
		if check, cerr := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "check"), Timeout: sys.TimeoutQuick}); cerr == nil && !check.OK() {
			_ = s.FS.Remove(sock)
		}
	}
	logFile := sock + ".log"
	res, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: detachArgs(dest, ports, sock, logFile), Quiet: true})
	if err != nil {
		return "", err
	}
	if !res.OK() {
		msg := "ssh gave no reason"
		if raw, rerr := s.FS.ReadFile(logFile); rerr == nil && strings.TrimSpace(string(raw)) != "" {
			msg = lastLine(string(raw))
		}
		_ = s.FS.Remove(logFile)
		return "", &RemoteError{Code: res.ExitCode, Message: explain(box, dest, res.ExitCode, msg) + ": " + msg}
	}
	return sock, nil
}

func DetachedOpen(ctx context.Context, s sys.Session, box Box) bool {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return false
	}
	_, sock := SocketPath(s.Getenv, box.Name)
	check, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "check"), Timeout: sys.TimeoutQuick})
	return err == nil && check.OK()
}

func CloseDetached(ctx context.Context, s sys.Session, box Box) (closed bool, err error) {
	dest, err := ParseDest(box.Dest)
	if err != nil {
		return false, fmt.Errorf("box %s: %w", box.Name, err)
	}
	_, sock := SocketPath(s.Getenv, box.Name)
	check, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "check"), Timeout: sys.TimeoutQuick})
	if err != nil {
		return false, err
	}
	if !check.OK() {
		_ = s.FS.Remove(sock)
		_ = s.FS.Remove(sock + ".log")
		return false, nil
	}
	exit, err := s.Runner.Run(ctx, sys.Cmd{Name: sshName(s), Args: controlArgs(dest, sock, "exit"), Timeout: sys.TimeoutQuick})
	if err != nil {
		return false, err
	}
	if !exit.OK() {
		return false, fmt.Errorf("the tunnel to %s did not close: %s", box.Name, lastLine(string(exit.Stderr)))
	}
	_ = s.FS.Remove(sock + ".log")
	return true, nil
}
