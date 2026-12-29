package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/testhooks"
)

const (
	testSlug   = "acme/web"
	testUser   = "abox-dev"
	testUID    = 1001
	testSecret = "gateway-secret-abcdef0123456789"
)

// rig: an upstream served by git http-backend, the fake host, the gateway, and a client git with the secret.
type rig struct {
	t        *testing.T
	dir      string
	bare     string
	host     *contracttest.RepoHostFake
	sock     string // the fake host's socket
	gw       *httptest.Server
	uid      atomic.Uint32
	upToken  atomic.Value // the password the upstream takes
	upPushes atomic.Int32 // receive-pack POSTs the upstream answered
	audit    syncBuf
	log      syncBuf
	answers  syncBuf // every header and body the gateway answered
	env      []string
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// tap records what the gateway answers.
type tap struct {
	http.ResponseWriter
	to *syncBuf
}

func (t tap) WriteHeader(code int) {
	_ = t.ResponseWriter.Header().Write(t.to)
	t.ResponseWriter.WriteHeader(code)
}

func (t tap) Write(p []byte) (int, error) {
	_, _ = t.to.Write(p)
	return t.ResponseWriter.Write(p)
}

func (t tap) Unwrap() http.ResponseWriter { return t.ResponseWriter }

func newRig(t *testing.T, password, renewPassword string) *rig {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed: the gateway's tests drive a real git")
	}
	if !testhooks.On {
		t.Skip("the gateway's tests need the test build (-tags aboxtesthooks): the upstream is http:// on loopback")
	}
	r := &rig{t: t, dir: t.TempDir()}
	r.uid.Store(testUID)
	home := filepath.Join(r.dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	r.env = append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"), "GIT_AUTHOR_NAME=dev", "GIT_AUTHOR_EMAIL=dev@example.com",
		"GIT_COMMITTER_NAME=dev", "GIT_COMMITTER_EMAIL=dev@example.com", "HTTP_PROXY=", "http_proxy=", "HTTPS_PROXY=", "https_proxy=")
	// the upstream: a bare repository with one commit on main, served by git http-backend behind Basic auth
	root := filepath.Join(r.dir, "upstream")
	r.bare = filepath.Join(root, testSlug+".git")
	r.git("", "-c", "init.defaultBranch=main", "init", "--bare", "-q", r.bare)
	r.git(r.bare, "config", "http.receivepack", "true")
	seed := filepath.Join(r.dir, "seed")
	r.git("", "-c", "init.defaultBranch=main", "init", "-q", seed)
	r.write(seed, "README.md", "hello\n")
	r.git(seed, "add", ".")
	r.git(seed, "commit", "-q", "-m", "first")
	r.git(seed, "push", "-q", r.bare, "main")
	r.upToken.Store(password)
	if renewPassword != "" {
		r.upToken.Store(renewPassword)
	}
	backend := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + home}}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, pass, ok := req.BasicAuth(); !ok || pass != r.upToken.Load().(string) {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/git-receive-pack") {
			r.upPushes.Add(1)
		}
		backend.ServeHTTP(w, req)
	}))
	t.Cleanup(up.Close)
	// the fake host, on its socket
	r.host = &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: testSlug, DefaultBranch: "main", CanPush: true}},
		Remote: up.URL, Password: password, RenewPassword: renewPassword}
	sock := filepath.Join(contracttest.ShortDir(t), "forge.sock")
	contracttest.Serve(t, sock, r.host)
	r.sock = sock
	s, err := New(Config{DevUser: testUser, DevUID: testUID, Secret: secret.New([]byte(testSecret)),
		Repos: func() ([]string, error) { return []string{testSlug, "acme/api"}, nil },
		Host:  &sys.RepoHost{Socket: sock, Provider: "forge"},
		Owner: func(netip.AddrPort, netip.AddrPort) (uint32, error) { return r.uid.Load(), nil },
		Audit: &r.audit, Log: &r.log, Names: func(context.Context) (string, string) { return "Forge", "pull request" }})
	if err != nil {
		t.Fatal(err)
	}
	r.gw = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s.ServeHTTP(tap{w, &r.answers}, req)
	}))
	t.Cleanup(r.gw.Close)
	// the client: git's store helper holds the account's secret for the gateway
	creds := filepath.Join(home, ".git-credentials")
	r.write(home, ".git-credentials", "http://"+testUser+":"+testSecret+"@"+strings.TrimPrefix(r.gw.URL, "http://")+"\n")
	r.write(home, ".gitconfig", "[credential]\n\thelper = store --file="+creds+"\n")
	return r
}

// url is the gateway's URL of slug.
func (r *rig) url(slug string) string { return r.gw.URL + "/" + slug + ".git" }

func (r *rig) write(dir, name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// git runs git in dir and fails the test when it fails.
func (r *rig) git(dir string, args ...string) string {
	r.t.Helper()
	out, err := r.try(dir, args...)
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// try runs git in dir and answers its output and error.
func (r *rig) try(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// upRef: the upstream's object id of ref ("" when it has none).
func (r *rig) upRef(ref string) string {
	out, err := r.try(r.bare, "rev-parse", "--verify", "-q", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// clone clones the repository through the gateway into a new folder.
func (r *rig) clone(name string) string {
	dir := filepath.Join(r.dir, name)
	r.git("", "clone", "-q", r.url(testSlug), dir)
	return dir
}

// commit adds a commit in dir.
func (r *rig) commit(dir, file string) {
	r.write(dir, file, file+"\n")
	r.git(dir, "add", ".")
	r.git(dir, "commit", "-q", "-m", "add "+file)
}

// noLeak: neither the host's token nor the gateway's secret is in an answer, the audit or the log.
func (r *rig) noLeak(tokens ...string) {
	r.t.Helper()
	for _, tok := range append(tokens, testSecret) {
		for what, text := range map[string]string{"an answer": r.answers.String(), "the audit": r.audit.String(), "the log": r.log.String()} {
			if strings.Contains(text, tok) {
				r.t.Errorf("%s holds a credential %q", what, tok)
			}
		}
	}
}
