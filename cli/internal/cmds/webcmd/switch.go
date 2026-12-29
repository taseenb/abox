package webcmd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// switcher is a foreground `abox web`'s switch service: a loopback HTTP server for the page's box switcher and
// fresh-link button. `/switch/<token>/<box>` and `/fresh/<token>/<box>` open that box's tunnel if closed, mint a login
// link and answer 303 to it; only a page holding the token (in the login link's fragment, which stays in the browser)
// can use them. `/start/<nonce>` is the link the browser opens once; the opener's argument is visible in the process
// list, so it holds the nonce, never the token.
type switcher struct {
	w     *web
	e     *cli.Env
	ctx   context.Context
	token string
	port  int
	srv   *http.Server

	mu     sync.Mutex              // one request at a time, so one sudo prompt at a time
	open   map[string]remote.Ports // the pages whose tunnel stays as long as this command
	pages  map[string]remote.Ports // each page that has a login of this command: its own box buttons ask manage.go
	opened []remote.Box
	own    string    // the box whose tunnel is this command itself: "" on the page of all the boxes
	asked  *question // manage.go
	all    *glances  // all.go: the page of all the boxes; nil without one
	closed bool

	startMu sync.Mutex // the start link's, apart from mu: a sudo prompt of a switch does not hold the first page up
	start   *startLink
}

type startLink struct {
	nonce    string
	base     string
	grant    secret.Secret
	fragment string
	until    time.Time
}

const startLinkTTL = 5 * time.Minute

func (s *switcher) startURL(base string, grant secret.Secret, fragment string) (string, error) {
	raw := make([]byte, switchTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	link := &startLink{nonce: base64.RawURLEncoding.EncodeToString(raw), base: base, grant: grant, fragment: fragment,
		until: s.e.Now().Add(startLinkTTL)}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.start = link
	return fmt.Sprintf("http://127.0.0.1:%d/start/%s", s.port, link.nonce), nil
}

func (s *switcher) dropStart() {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.start = nil
}

func (s *switcher) takeStart(nonce string) *startLink {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	link := s.start
	if link == nil || subtle.ConstantTimeCompare([]byte(nonce), []byte(link.nonce)) != 1 {
		return nil
	}
	s.start = nil
	if s.e.Now().After(link.until) {
		return nil
	}
	return link
}

const switchTokenBytes = 32

// startSwitch serves next to the tunnel of its own box, or for the page of all the boxes (own: "").
func (w *web) startSwitch(ctx context.Context, e *cli.Env, own string, ports remote.Ports, all *glances) (*switcher, error) {
	raw := make([]byte, switchTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	open := map[string]remote.Ports{}
	if own != "" {
		open[own] = ports
	}
	s := &switcher{
		w: w, e: e, ctx: ctx,
		token: base64.RawURLEncoding.EncodeToString(raw),
		port:  ln.Addr().(*net.TCPAddr).Port,
		own:   own,
		open:  open,
		pages: maps.Clone(open),
		all:   all,
	}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

func (s *switcher) Close() {
	_ = s.srv.Close()
	s.dropStart()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 30*time.Second)
	defer cancel()
	for _, box := range s.opened {
		s.closeTunnel(ctx, box)
	}
}

func (s *switcher) closeTunnel(ctx context.Context, box remote.Box) {
	if _, err := remote.CloseDetached(ctx, s.e.Session, box); err != nil {
		s.e.Warnf("the tunnel to %s did not close: %v. Run abox -b %s web close to close it", box.Name, err, box.Name)
		return
	}
	fmt.Fprintf(s.e.Err, "tunnel to %s closed\n", box.Name)
}

func (s *switcher) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	h := rw.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	refuse := func(status int, msg string) { plain(rw, status, msg) }
	parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/"), "/")
	asks := len(parts) == 4 && (parts[0] == "remove" || parts[0] == "purge")
	switch {
	case req.Method != http.MethodGet && (req.Method != http.MethodPost || !asks):
		refuse(http.StatusMethodNotAllowed, "only GET")
		return
	case req.Host != "127.0.0.1:"+strconv.Itoa(s.port): // a name that resolves here (DNS rebinding) is not this service
		refuse(http.StatusForbidden, "not this host")
		return
	case parts[0] == allPath:
		s.servesAll(rw, req, strings.Join(parts[1:], "/"))
		return
	case req.Header.Get("Sec-Fetch-Mode") != "navigate":
		// a page's script cannot drive it, and a request without a fetch mode is no browser's
		refuse(http.StatusForbidden, "only a link the person follows")
		return
	}
	if len(parts) == 2 && parts[0] == "start" {
		link := s.takeStart(parts[1])
		if link == nil {
			refuse(http.StatusNotFound, "not found")
			return
		}
		if link.grant.IsEmpty() {
			h.Del("Content-Type")
			h.Set("Location", link.base+"#"+link.fragment)
			rw.WriteHeader(http.StatusSeeOther)
			return
		}
		sys.RedirectToLink(rw, link.base, link.grant, "&"+link.fragment)
		return
	}
	known := asks || (len(parts) == 3 && (parts[0] == "switch" || parts[0] == "fresh" || parts[0] == "boxes"))
	if !known || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(s.token)) != 1 {
		refuse(http.StatusNotFound, "not found")
		return
	}
	if asks || parts[0] == "boxes" {
		s.manage(rw, req, parts[0], parts[2], parts[len(parts)-1])
		return
	}
	box, err := s.w.client.Box(parts[2])
	if err != nil {
		refuse(http.StatusNotFound, "no box of that name is registered")
		return
	}
	ports, grant, others, err := s.login(box)
	if err != nil {
		s.e.Warnf("the page asked to log in to %s, which failed: %v", box.Name, err)
		refuse(http.StatusBadGateway, fmt.Sprintf("abox web could not log in to %s: %v\n\nThe terminal where abox web runs shows more.", box.Name, err))
		return
	}
	defer grant.Destroy()
	sys.RedirectToLink(rw, remote.BaseURL(ports.Local), grant, "&"+s.w.fragment(box.Name, ports.Local, s, others))
}

func (s *switcher) login(box remote.Box) (remote.Ports, secret.Secret, *around, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return remote.Ports{}, secret.Secret{}, nil, errors.New("abox web is ending")
	}
	ctx, e := s.ctx, s.e
	fmt.Fprintf(e.Err, "the page asked for %s: logging in ...\n", box.Name)
	ports, ok := s.open[box.Name]
	if ok && box.Name != s.own && !remote.DetachedOpen(ctx, e.Session, box) {
		// the box or this computer slept, or another terminal closed it
		s.forget(box.Name)
		ok = false
	}
	if !ok {
		var err error
		if ports, err = s.w.prepare(ctx, e, box); err != nil {
			return remote.Ports{}, secret.Secret{}, nil, err
		}
	}
	others := s.w.lookAround(ctx, e, box.Name)
	if !ok {
		keep, err := s.tunnel(ctx, e, box, ports)
		if err != nil {
			return remote.Ports{}, secret.Secret{}, nil, err
		}
		if keep {
			s.open[box.Name] = ports
		}
	}
	s.pages[box.Name] = ports
	grant, err := s.w.mint(ctx, e, box, ports.Box)
	if err == nil {
		s.all.again(box.Name) // its password is known now
	}
	return ports, grant, others, err
}

// forget leaves out a tunnel that is no more.
func (s *switcher) forget(name string) {
	delete(s.open, name)
	s.opened = slices.DeleteFunc(s.opened, func(box remote.Box) bool { return box.Name == name })
}

// tunnel has a tunnel to box: the one a --detach left open, the box's own of an abox web in another terminal (keep is
// false: it may end before this command), or a new one, which this command closes at its end.
func (s *switcher) tunnel(ctx context.Context, e *cli.Env, box remote.Box, ports remote.Ports) (keep bool, err error) {
	if remote.DetachedOpen(ctx, e.Session, box) {
		return true, nil
	}
	if err := s.w.free(ctx, e, box, ports); err != nil {
		var held *remote.PortHeld
		if !errors.As(err, &held) || !held.State.Usable() {
			return false, err
		}
		fmt.Fprintf(e.Err, "using the tunnel of your abox web to %s on %s\n", box.Name, remote.BaseURL(ports.Local))
		return false, nil
	}
	if _, err := remote.StartDetached(ctx, e.Session, box, ports); err != nil {
		return false, err
	}
	s.opened = append(s.opened, box)
	fmt.Fprintf(e.Err, "tunnel to %s open on %s until abox web ends\n", box.Name, remote.BaseURL(ports.Local))
	return true, nil
}
