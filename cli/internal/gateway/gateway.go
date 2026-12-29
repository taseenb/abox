// Package gateway is the git gateway: a loopback HTTP server, in agentd's account, through which the
// person's account (and no other) fetches and pushes the configured repositories with the repository host's
// credential, which never reaches the caller. A push to the default branch, a tag or any ref outside refs/heads/ is
// refused whole before anything is sent upstream, with the lines git shows as remote: that name the fix; a draft
// change opens through the host (the one open of its branch, else a new one), and the box's access to a repository
// is read through it.
package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// Host is the repository host as the gateway asks it (*sys.RepoHost).
type Host interface {
	RemoteURL(ctx context.Context, slug string) (string, error)
	Credential(ctx context.Context, slug, use string, renew bool) (sys.GitCredential, error)
	Repo(ctx context.Context, slug string) (sys.RepoState, error)
	OpenChange(ctx context.Context, slug, head, base, title, body string) (string, error)
	OpenChangeFor(ctx context.Context, slug, head string) (string, error)
	Access(ctx context.Context, slug string, change bool) (sys.RepoAccess, error)
}

// Config is what the gateway serves and whom.
type Config struct {
	// DevUser and DevUID: the person's account, the only caller (HTTP Basic's user and the socket's owner).
	DevUser string
	DevUID  uint32
	// Secret: the account's password at the gateway.
	Secret secret.Secret
	// Repos answers the configured repositories' slugs (the deployed configuration), asked on each request.
	Repos func() ([]string, error)
	Host  Host
	// Owner answers the uid owning the TCP socket client to server (sys.TCPOwner).
	Owner func(client, server netip.AddrPort) (uint32, error)
	// Audit gets one JSON line per push and per draft; Log one line at start and one per upstream failure.
	Audit, Log io.Writer
	// Client reaches the repository host's remote (nil: one with the environment's proxy).
	Client *http.Client
	Now    func() time.Time
	// Names answers the host's title (its manifest's name) and its word for a change (health's words) for the lines
	// git shows; nil, or a word that is not plain: "the repo host" and "change".
	Names func(ctx context.Context) (title, change string)
}

// Server is the gateway's http.Handler.
type Server struct {
	cfg     Config
	client  *http.Client
	writeMu sync.Mutex
}

// New checks cfg and answers its server.
func New(cfg Config) (*Server, error) {
	switch {
	case cfg.DevUser == "":
		return nil, errors.New("the gateway has no account to serve")
	case cfg.Secret.IsEmpty():
		return nil, errors.New("the gateway has no secret")
	case cfg.Repos == nil || cfg.Host == nil || cfg.Owner == nil:
		return nil, errors.New("the gateway has no repositories, repository host or caller check")
	}
	if cfg.Audit == nil {
		cfg.Audit = io.Discard
	}
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableCompression: true,
			ForceAttemptHTTP2: true, TLSHandshakeTimeout: 30 * time.Second, ResponseHeaderTimeout: 10 * time.Minute}}
	}
	// a redirect would carry the credential elsewhere: never followed
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Server{cfg: cfg, client: &c}, nil
}

// Serve answers on ln until it closes.
func (s *Server) Serve(ln net.Listener) error {
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	return srv.Serve(ln)
}

const (
	callerOnly = "only the person's account may use the gateway"
	realm      = `Basic realm="abox"`
)

// gitPath: /OWNER/REPO.git/ then the smart HTTP route.
var gitPath = regexp.MustCompile(`^/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)\.git/(info/refs|git-upload-pack|git-receive-pack)$`)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if uid, err := s.caller(r); err != nil || uid != s.cfg.DevUID {
		http.Error(w, callerOnly, http.StatusForbidden)
		return
	}
	user, pass, ok := r.BasicAuth()
	if !ok {
		w.Header().Set("WWW-Authenticate", realm)
		http.Error(w, "the gateway asks the account's secret", http.StatusUnauthorized)
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(s.cfg.DevUser))
	passOK := s.cfg.Secret.Matches([]byte(pass))
	if userOK != 1 || !passOK {
		http.Error(w, callerOnly, http.StatusForbidden)
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, box.GatewayAccessPath); ok {
		if r.Method != http.MethodGet {
			http.Error(w, "the access endpoint takes GET", http.StatusMethodNotAllowed)
			return
		}
		s.access(w, r, rest)
		return
	}
	if r.URL.Path == box.GatewayDraftPath {
		if r.Method != http.MethodPost {
			http.Error(w, "the draft endpoint takes POST", http.StatusMethodNotAllowed)
			return
		}
		s.draft(w, r)
		return
	}
	m := gitPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	slug, found := s.configured(m[1] + "/" + m[2])
	if !found {
		http.Error(w, "abox: "+notServed(m[1]+"/"+m[2]), http.StatusNotFound) // git shows it as remote:
		return
	}
	route := m[3]
	switch {
	case route == "info/refs" && r.Method == http.MethodGet:
		service := r.URL.Query().Get("service")
		if service != "git-upload-pack" && service != "git-receive-pack" {
			http.Error(w, "the gateway serves git's smart HTTP only", http.StatusForbidden)
			return
		}
		s.forward(w, r, slug, "/info/refs?service="+service, useOf(service), r.Body)
	case route == "git-upload-pack" && r.Method == http.MethodPost:
		s.forward(w, r, slug, "/git-upload-pack", "fetch", r.Body)
	case route == "git-receive-pack" && r.Method == http.MethodPost:
		s.push(w, r, slug)
	default:
		http.NotFound(w, r)
	}
}

func useOf(service string) string {
	if service == "git-receive-pack" {
		return "push"
	}
	return "fetch"
}

// configured answers the configured slug that is slug (case aside, as the repository host reads it).
func (s *Server) configured(slug string) (string, bool) {
	repos, err := s.cfg.Repos()
	if err != nil {
		s.logf("the configured repositories could not be read: %v", err)
		return "", false
	}
	for _, r := range repos {
		if strings.EqualFold(r, slug) {
			return r, true
		}
	}
	return "", false
}

func (s *Server) caller(r *http.Request) (uint32, error) {
	client, server, err := sys.RequestPeers(r)
	if err != nil {
		return 0, err
	}
	return s.cfg.Owner(client, server)
}

func (s *Server) logf(format string, args ...any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	fmt.Fprintf(s.cfg.Log, "%s %s\n", s.cfg.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// auditLine is one line of the audit: a push or a draft and what came of it.
type auditLine struct {
	Time       string   `json:"time"`
	Op         string   `json:"op"`
	Repository string   `json:"repository"`
	Refs       []string `json:"refs,omitempty"`
	Head       string   `json:"head,omitempty"`
	Change     bool     `json:"change,omitempty"`
	Outcome    string   `json:"outcome"`
	Reason     string   `json:"reason,omitempty"`
	URL        string   `json:"url,omitempty"`
}

func (s *Server) audit(a auditLine) {
	a.Time = s.cfg.Now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(a)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.cfg.Audit.Write(append(data, '\n'))
}
