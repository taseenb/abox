package contracttest

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// RepoHostFake is a fake repo-host@1 provider of the eight routes the chassis reads (sys.RepoHost):
type RepoHostFake struct {
	Health     FakeHealth
	Repos      []FakeRepo
	Truncated  bool
	Notes      []string
	Trees      map[string]FakeTree
	Checks     []FakeCheck
	Remote     string
	Errors     map[string]FakeError
	SlugErrors map[string]FakeError
	// Password and RenewPassword: POST /repo/credential's password, and the one a renew answers (repohostwrite.go).
	Password, RenewPassword string
	// Access: GET /repo/access's answer by slug (default: the repository's CanPush for push, change and paths, health's login,
	// the kind "app" and the credential "The box's fake App" in App mode, else "classic" and "The box's token").
	// NoAccess: a host without the read (it answers 404). Revision1: a provider built for revision 1 (no credential).
	Access    map[string]FakeAccess
	NoAccess  bool
	Revision1 bool
	// Accounts: GET /account's answer by handle; one that is not there is refused.
	Accounts map[string]string

	mu          sync.Mutex
	seen        []string
	credentials []FakeCredentialAsk
	changes     []FakeChange
}

// FakeHealth: auth mode (a word shown as given, "token" by default), login, commit author, repositories unavailable now.
type FakeHealth struct {
	Auth        string
	Login       string
	AuthorName  string
	AuthorEmail string
	Unavailable map[string]string
}

// FakeRepo is one repository the host serves.
type FakeRepo struct {
	Slug          string
	DefaultBranch string
	CanPush       bool
	Private       bool
}

// FakeAccess is GET /repo/access's answer for one repository (Change and Paths, revision 3's, are answered
// only when asked; nil: Push's).
type FakeAccess struct {
	Push       FakeVerdict
	Change     *FakeVerdict
	Paths      *FakeVerdict
	Login      string
	Kind       string
	Credential string
}

// FakeVerdict is one question of access: OK, or not and Why.
type FakeVerdict struct {
	OK  bool
	Why string
}

// FakeTree is a repository's content as GET /repo/files reads it: root entries and files by name.
type FakeTree struct {
	Root  []FakeEntry
	Files map[string]string
}

// FakeEntry is a root entry: its name and type ("file", "dir", "symlink", "submodule").
type FakeEntry struct{ Name, Type string }

// FakeCheck is a GET /checks row: name, level ("ok", "warn", "fail") and text; revision 2's about ("credential",
// "access", "" neither) and repo (an access row's repository) when set.
type FakeCheck struct{ Name, Level, Text, About, Repo string }

// FakeError is a HostErrorBody: the text, its kind ("auth", "rate", "transient", "refused"; "" omits it: not a
// provider's own answer), hint, retry_after (seconds). Status 0 is the kind's (auth 401, rate 429, transient 503,
// refused 403).
type FakeError struct {
	Status     int
	Kind       string
	Error      string
	Hint       string
	RetryAfter int
}

// FakeLogin is the login the zero FakeHealth acts as.
const FakeLogin = "abox-test-bot"

func (f *RepoHostFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.RequestURI)
	f.mu.Unlock()
	if r.Method == http.MethodPost {
		f.post(w, r)
		return
	}
	if r.Method != http.MethodGet {
		f.refuse(w, http.StatusNotFound, r.Method+" "+r.URL.Path+" is not an operation of repo-host@1 this fake serves")
		return
	}
	if e, ok := f.Errors[r.URL.Path]; ok {
		fail(w, e)
		return
	}
	q := r.URL.Query()
	slug := q.Get("slug")
	switch r.URL.Path {
	case "/health":
		answer(w, f.health())
	case "/repos":
		repos := []map[string]any{}
		for _, repo := range f.Repos {
			repos = append(repos, map[string]any{"slug": repo.Slug, "default_branch": repo.DefaultBranch, "can_push": repo.CanPush,
				"private": repo.Private})
		}
		out := map[string]any{"repos": repos}
		if f.Truncated {
			out["truncated"] = true
		}
		if len(f.Notes) > 0 {
			out["notes"] = f.Notes
		}
		answer(w, out)
	case "/repo", "/repo/files":
		if slug == "" {
			f.refuse(w, http.StatusUnprocessableEntity, "slug is required")
			return
		}
		if e, ok := f.SlugErrors[slug]; ok {
			fail(w, e)
			return
		}
		i := slices.IndexFunc(f.Repos, func(repo FakeRepo) bool { return repo.Slug == slug })
		if r.URL.Path == "/repo" {
			if i < 0 {
				answer(w, map[string]any{"slug": slug, "exists": false, "default_branch": nil, "can_push": false})
				return
			}
			repo := f.Repos[i]
			answer(w, map[string]any{"slug": repo.Slug, "exists": true, "default_branch": repo.DefaultBranch, "can_push": repo.CanPush,
				"private": repo.Private})
			return
		}
		if i < 0 {
			f.refuse(w, http.StatusForbidden, "repository "+slug+" not found")
			return
		}
		tree, has := f.Trees[slug]
		root, files := []map[string]any{}, []map[string]any{}
		for _, e := range tree.Root {
			root = append(root, map[string]any{"name": e.Name, "type": e.Type})
		}
		for _, name := range q["names"] {
			if text, ok := tree.Files[name]; ok {
				files = append(files, map[string]any{"name": name, "text": text})
			}
		}
		answer(w, map[string]any{"empty": !has, "root": root, "files": files})
	case "/repo/access":
		if f.NoAccess {
			f.refuse(w, http.StatusNotFound, "GET /repo/access is not an operation of this repo-host@1 provider")
			return
		}
		if slug == "" {
			f.refuse(w, http.StatusUnprocessableEntity, "slug is required")
			return
		}
		if e, ok := f.SlugErrors[slug]; ok {
			fail(w, e)
			return
		}
		answer(w, f.access(slug, q.Get("change") == "1", len(q["paths"]) > 0))
	case "/account":
		handle := q.Get("handle")
		if f.Accounts[handle] == "" {
			f.refuse(w, http.StatusForbidden, "the fake has no account "+handle)
			return
		}
		answer(w, map[string]any{"account": f.Accounts[handle]})
	case "/repo/remote":
		if slug == "" {
			f.refuse(w, http.StatusUnprocessableEntity, "slug is required")
			return
		}
		base := f.Remote
		if base == "" {
			base = "https://forge.example"
		}
		answer(w, map[string]any{"url": base + "/" + slug + ".git"})
	case "/changes":
		if slug == "" {
			f.refuse(w, http.StatusUnprocessableEntity, "slug is required")
			return
		}
		if e, ok := f.SlugErrors[slug]; ok {
			fail(w, e)
			return
		}
		answer(w, map[string]any{"changes": f.openChanges(slug, q.Get("head"))})
	case "/checks":
		rows := []map[string]any{}
		for _, c := range f.Checks {
			row := map[string]any{"name": c.Name, "level": c.Level, "text": c.Text}
			if c.About != "" {
				row["about"] = c.About
			}
			if c.Repo != "" {
				row["repo"] = c.Repo
			}
			rows = append(rows, row)
		}
		answer(w, map[string]any{"checks": rows})
	default:
		f.refuse(w, http.StatusNotFound, "GET "+r.URL.Path+" is not an operation of repo-host@1 this fake serves")
	}
}

// Seen: each request sent, "METHOD TARGET" (r.RequestURI).
func (f *RepoHostFake) Seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *RepoHostFake) access(slug string, change, paths bool) map[string]any {
	health := f.health()
	a, set := f.Access[slug]
	if !set {
		a = FakeAccess{Push: FakeVerdict{Why: "The fake holds no repository " + slug + "."}}
		if i := slices.IndexFunc(f.Repos, func(repo FakeRepo) bool { return repo.Slug == slug }); i >= 0 {
			a.Push = FakeVerdict{OK: f.Repos[i].CanPush}
			if !a.Push.OK {
				a.Push.Why = "Give " + health["login"].(string) + " write access to " + slug + "."
			}
		}
	}
	if a.Login == "" {
		a.Login = health["login"].(string)
	}
	if a.Kind == "" {
		a.Kind = "classic"
		if health["auth"] == "app" {
			a.Kind = "app"
		}
	}
	if a.Credential == "" {
		a.Credential = "The box's token"
		if health["auth"] == "app" {
			a.Credential = "The box's fake App"
		}
	}
	verdict := func(v FakeVerdict) map[string]any {
		out := map[string]any{"ok": v.OK}
		if v.Why != "" {
			out["why"] = v.Why
		}
		return out
	}
	out := map[string]any{"push": verdict(a.Push), "login": a.Login, "kind": a.Kind}
	if !f.Revision1 {
		out["credential"] = a.Credential
	}
	if change {
		c := a.Push
		if a.Change != nil {
			c = *a.Change
		}
		out["change"] = verdict(c)
	}
	if paths {
		p := a.Push
		if a.Paths != nil {
			p = *a.Paths
		}
		out["paths"] = verdict(p)
	}
	return out
}

func (f *RepoHostFake) health() map[string]any {
	h := f.Health
	if h.Auth == "" {
		h.Auth = "token"
	}
	if h.Login == "" {
		h.Login = FakeLogin
	}
	if h.AuthorName == "" {
		h.AuthorName = h.Login
	}
	if h.AuthorEmail == "" {
		h.AuthorEmail = h.Login + "@users.noreply.forge.example"
	}
	unavailable := h.Unavailable
	if unavailable == nil {
		unavailable = map[string]string{}
	}
	return map[string]any{"status": "ok", "auth": h.Auth, "login": h.Login,
		"author": map[string]any{"name": h.AuthorName, "email": h.AuthorEmail}, "unavailable": unavailable}
}

func (f *RepoHostFake) refuse(w http.ResponseWriter, status int, text string) {
	fail(w, FakeError{Status: status, Kind: "refused", Error: text})
}

func fail(w http.ResponseWriter, e FakeError) {
	status := e.Status
	if status == 0 {
		status = map[string]int{"auth": http.StatusUnauthorized, "rate": http.StatusTooManyRequests,
			"transient": http.StatusServiceUnavailable, "refused": http.StatusForbidden}[e.Kind]
	}
	if status == 0 {
		status = http.StatusForbidden
	}
	body := map[string]any{"error": e.Error}
	if e.Kind != "" {
		body["kind"] = e.Kind
	}
	if e.Hint != "" {
		body["hint"] = e.Hint
	}
	if e.RetryAfter > 0 {
		body["retry_after"] = e.RetryAfter
	}
	data, _ := json.Marshal(body)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

// FakeProvider is the provider id BindRepoHost's socket is named by (no real host's).
const FakeProvider = "forge"

// BindRepoHost serves h as FakeProvider's repo-host@1 socket under the box's root, as sys.RepoHostOf finds it: the
// socket in a short folder (103-byte macOS limit) that ROOT/run/abox-svc/repo-host-1 links to; it returns the socket.
func BindRepoHost(t testing.TB, root string, h http.Handler) string {
	t.Helper()
	dir := ShortDir(t)
	sock := filepath.Join(dir, FakeProvider+".sock")
	Serve(t, sock, h)
	folder := filepath.Join(root, "run", "abox-svc", "repo-host-1")
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(folder)
	if err := os.Symlink(dir, folder); err != nil {
		t.Fatal(err)
	}
	return sock
}

// DeadRepoHost is BindRepoHost's socket with nothing listening (a provider that is down).
func DeadRepoHost(t testing.TB, root string) string {
	t.Helper()
	dir := ShortDir(t)
	sock := filepath.Join(dir, FakeProvider+".sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	folder := filepath.Join(root, "run", "abox-svc", "repo-host-1")
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(folder)
	if err := os.Symlink(dir, folder); err != nil {
		t.Fatal(err)
	}
	return sock
}
