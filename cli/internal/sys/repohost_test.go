package sys

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// The client of repo-host@1: each route against the fake provider, error answers as Go values, each request bounded.

// serveHost serves h on a short socket and answers a client of it.
func serveHost(t *testing.T, h http.Handler) *RepoHost {
	t.Helper()
	sock := filepath.Join(contracttest.ShortDir(t), "h.sock")
	contracttest.Serve(t, sock, h)
	return &RepoHost{Socket: sock, Provider: "github"}
}

// The one socket under the box's root: none is ErrNoRepoHost (the callers' one sentence); two are an error.
func TestTheRepoHostIsTheOneSocketOfItsFolder(t *testing.T) {
	root := t.TempDir()
	if _, err := RepoHostOf(OSFS{}, root); !errors.Is(err, ErrNoRepoHost) ||
		err.Error() != "no repo host extension is installed (repo-host@1). Add one with sudo abox ext add ID" {
		t.Errorf("no folder: %v", err)
	}
	dir := contracttest.ShortDir(t)
	folder := filepath.Join(root, "run", "abox-svc", "repo-host-1")
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, folder); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.sock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RepoHostOf(OSFS{}, root); !errors.Is(err, ErrNoRepoHost) {
		t.Errorf("a file that is no socket: %v", err)
	}
	contracttest.Serve(t, filepath.Join(dir, "github.sock"), &contracttest.RepoHostFake{})
	h, err := RepoHostOf(OSFS{}, root)
	if err != nil || h.Socket != filepath.Join(dir, "github.sock") || h.Provider != "github" {
		t.Errorf("one: %+v %v", h, err)
	}
	contracttest.Serve(t, filepath.Join(dir, "other.sock"), &contracttest.RepoHostFake{})
	if _, err := RepoHostOf(OSFS{}, root); err == nil || errors.Is(err, ErrNoRepoHost) || !strings.Contains(err.Error(), "the sockets of several providers (github, other)") {
		t.Errorf("two: %v", err)
	}
}

func TestTheRepoHostClientReadsEachRoute(t *testing.T) {
	fake := &contracttest.RepoHostFake{
		Health: contracttest.FakeHealth{Auth: "app", Login: "abox-app[bot]", Unavailable: map[string]string{"o/gone": "not-installed"}},
		Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true, Private: true},
			{Slug: "o/s", DefaultBranch: "trunk"}},
		Truncated: true, Notes: []string{"the installation of other is suspended"},
		Trees: map[string]contracttest.FakeTree{"o/r": {Root: []contracttest.FakeEntry{{Name: "README.md", Type: "file"}, {Name: "src", Type: "dir"}},
			Files: map[string]string{"README.md": "# r\n", "go.mod": "module r\n"}}},
		Checks: []contracttest.FakeCheck{{Name: "github credential", Level: "ok", Text: "App key accepted", About: "credential"}, {Name: "installation reach", Level: "warn", Text: "o/s is not covered"},
			{Name: "github access o/r", Level: "ok", Text: "can push", About: "access", Repo: "o/r"}},
	}
	h := serveHost(t, fake)
	ctx := context.Background()

	health, err := h.Health(ctx)
	want := HostHealth{Status: "ok", Auth: "app", Login: "abox-app[bot]", Author: CommitAuthor{Name: "abox-app[bot]", Email: "abox-app[bot]@users.noreply.forge.example"},
		Unavailable: map[string]string{"o/gone": "not-installed"}}
	if err != nil || !reflect.DeepEqual(health, want) {
		t.Errorf("health: %+v %v", health, err)
	}
	list, err := h.Repos(ctx)
	if err != nil || !reflect.DeepEqual(list, RepoList{Repos: []RepoSummary{{Slug: "o/r", DefaultBranch: "main", CanPush: true, Private: true},
		{Slug: "o/s", DefaultBranch: "trunk"}}, Truncated: true, Notes: []string{"the installation of other is suspended"}}) {
		t.Errorf("repos: %+v %v", list, err)
	}
	state, err := h.Repo(ctx, "o/r")
	if err != nil || !state.Exists || state.DefaultBranch != "main" || !state.CanPush || state.Private == nil || !*state.Private {
		t.Errorf("repo: %+v %v", state, err)
	}
	// one the host does not know: exists false, no branch (null), no private
	if state, err := h.Repo(ctx, "o/none"); err != nil || state.Exists || state.DefaultBranch != "" || state.Private != nil || state.Slug != "o/none" {
		t.Errorf("a repository the host does not know: %+v %v", state, err)
	}
	files, err := h.Files(ctx, "o/r", []string{"README.md", "go.mod", "missing.txt"})
	if err != nil || files.Empty || !reflect.DeepEqual(files.Root, []RootEntry{{"README.md", "file"}, {"src", "dir"}}) ||
		!reflect.DeepEqual(files.Files, []RepoFile{{"README.md", "# r\n"}, {"go.mod", "module r\n"}}) {
		t.Errorf("files: %+v %v", files, err)
	}
	if files, err := h.Files(ctx, "o/s", nil); err != nil || !files.Empty || len(files.Files) != 0 {
		t.Errorf("an empty repository's files: %+v %v", files, err)
	}
	checks, err := h.Checks(ctx, []string{"o/r"}, []string{"o/r", "o/s"})
	if err != nil || !reflect.DeepEqual(checks, []HostCheck{{Name: "github credential", Level: "ok", Text: "App key accepted", About: CheckAboutCredential},
		{Name: "installation reach", Level: "warn", Text: "o/s is not covered"}, {Name: "github access o/r", Level: "ok", Text: "can push", About: CheckAboutAccess, Repo: "o/r"}}) {
		t.Errorf("checks: %+v %v", checks, err)
	}
	// each list a repeated name (the provider's decodeQuery), every slug escaped
	wantSeen := []string{"GET /health", "GET /repos", "GET /repo?slug=o%2Fr", "GET /repo?slug=o%2Fnone",
		"GET /repo/files?names=README.md&names=go.mod&names=missing.txt&slug=o%2Fr", "GET /repo/files?slug=o%2Fs",
		"GET /checks?managed=o%2Fr&managed=o%2Fs&repos=o%2Fr"}
	if got := fake.Seen(); !slices.Equal(got, wantSeen) {
		t.Errorf("asked:\n got %q\nwant %q", got, wantSeen)
	}
}

// access: the push verdict (and change's, asked with change=1), who the credential acts as, its kind; a host without
// the read answers 404, which is ErrNoAccessRead (the caller reads repo's can_push); a refusal is the host's answer.
func TestTheRepoHostClientReadsAccess(t *testing.T) {
	fake := &contracttest.RepoHostFake{
		Health: contracttest.FakeHealth{Auth: "app", Login: "abox-app[bot]"},
		Repos:  []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true}, {Slug: "o/ro", DefaultBranch: "main"}},
		Access: map[string]contracttest.FakeAccess{"o/pr": {Push: contracttest.FakeVerdict{OK: true},
			Change: &contracttest.FakeVerdict{Why: "Give the token pull_requests: write on o/pr."}, Login: "octobot", Kind: "fine-grained"}},
		SlugErrors: map[string]contracttest.FakeError{"o/slow": {Kind: "transient", Error: "GitHub did not answer the push check of o/slow"}},
	}
	h := serveHost(t, fake)
	ctx := context.Background()
	if a, err := h.Access(ctx, "o/r", true); err != nil || !reflect.DeepEqual(a, RepoAccess{Push: AccessVerdict{OK: true}, Change: &AccessVerdict{OK: true},
		Login: "abox-app[bot]", Kind: "app", Credential: "The box's fake App"}) {
		t.Errorf("o/r: %+v %v", a, err)
	}
	if a, err := h.Access(ctx, "o/ro", false); err != nil || !reflect.DeepEqual(a, RepoAccess{Push: AccessVerdict{Why: "Give abox-app[bot] write access to o/ro."},
		Login: "abox-app[bot]", Kind: "app", Credential: "The box's fake App"}) {
		t.Errorf("o/ro: %+v %v", a, err)
	}
	if a, err := h.Access(ctx, "o/pr", true); err != nil || a.Change == nil || a.Change.OK || a.Kind != "fine-grained" || a.Login != "octobot" || !a.Push.OK {
		t.Errorf("o/pr: %+v %v", a, err)
	}
	var he *RepoHostError
	if _, err := h.Access(ctx, "o/slow", true); !errors.As(err, &he) || he.Kind != "transient" || errors.Is(err, ErrNoAccessRead) {
		t.Errorf("o/slow: %#v", err)
	}
	fake.NoAccess = true
	if _, err := h.Access(ctx, "o/r", true); !errors.Is(err, ErrNoAccessRead) {
		t.Errorf("a host without access: %#v", err)
	}
	wantSeen := []string{"GET /repo/access?change=1&slug=o%2Fr", "GET /repo/access?slug=o%2Fro", "GET /repo/access?change=1&slug=o%2Fpr",
		"GET /repo/access?change=1&slug=o%2Fslow", "GET /repo/access?change=1&slug=o%2Fr"}
	if got := fake.Seen(); !slices.Equal(got, wantSeen) {
		t.Errorf("asked:\n got %q\nwant %q", got, wantSeen)
	}
}

func TestARepoHostsErrorAnswerIsAGoValue(t *testing.T) {
	fake := &contracttest.RepoHostFake{
		Errors: map[string]contracttest.FakeError{"/health": {Kind: "auth", Error: "GitHub rejected the token", Hint: "Run sudo abox github token to replace it."},
			"/checks": {Kind: "rate", Error: "GitHub's rate limit", RetryAfter: 60}},
		SlugErrors: map[string]contracttest.FakeError{"o/r": {Kind: "refused", Error: "the App is not installed on o/r", Hint: "install it: https://github.com/apps/x"}},
	}
	h := serveHost(t, fake)
	ctx := context.Background()
	var he *RepoHostError
	if _, err := h.Health(ctx); !errors.As(err, &he) || *he != (RepoHostError{Op: "repo-host@1 health", Status: 401, Kind: "auth",
		Text: "GitHub rejected the token", Hint: "Run sudo abox github token to replace it."}) || err.Error() != "GitHub rejected the token" || !RepoHostAnswered(err) {
		t.Errorf("health: %#v", err)
	}
	if _, err := h.Repo(ctx, "o/r"); !errors.As(err, &he) || he.Status != 403 || he.Kind != "refused" || he.Hint != "install it: https://github.com/apps/x" {
		t.Errorf("repo: %#v", err)
	}
	if _, err := h.Files(ctx, "o/r", []string{"README.md"}); !errors.As(err, &he) || he.Op != "repo-host@1 repo" || he.Text != "the App is not installed on o/r" {
		t.Errorf("files: %#v", err)
	}
	if _, err := h.Checks(ctx, nil, nil); !errors.As(err, &he) || he.Status != 429 || he.RetryAfter != time.Minute {
		t.Errorf("checks: %#v", err)
	}

	// an answer with no kind is no provider's own (the plumbing's): one with an error's text, one with none
	bridge := serveHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"repo-host@1: GET /repos is refused"}` + "\n"))
		case "/health":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("the provider is down\n"))
		case "/repo":
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte(`{"error":"short and stout","kind":"teapot"}`))
		}
	}))
	if _, err := bridge.Repos(ctx); !errors.As(err, &he) || RepoHostAnswered(err) || he.Status != 403 ||
		he.Text != "repo-host@1: GET /repos is refused" {
		t.Errorf("an answer with no kind: %#v", err)
	}
	if _, err := bridge.Health(ctx); !errors.As(err, &he) || he.Text != "repo-host@1 health: the provider answered 503" || he.Kind != "" {
		t.Errorf("an answer that is no HostErrorBody: %#v", err)
	}
	// a kind the contract does not know reads as its status's
	if _, err := bridge.Repo(ctx, "o/r"); !errors.As(err, &he) || he.Kind != "refused" || !RepoHostAnswered(err) {
		t.Errorf("an unknown kind: %#v", err)
	}
}

func TestARepoHostAnswerNotTheContractsIsRefused(t *testing.T) {
	h := serveHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte(`{"status":"starting"}`))
		case "/checks":
			_, _ = w.Write([]byte(`{"checks":[{"name":"github credential","level":"bad","text":"x"}]}`))
		case "/repos":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/repo":
			_, _ = w.Write([]byte(`not json`))
		}
	}))
	ctx := context.Background()
	for what, err := range map[string]error{
		"its status is \"starting\"":                          func() error { _, err := h.Health(ctx); return err }(),
		"checks[0] is \"github credential\" at level \"bad\"": func() error { _, err := h.Checks(ctx, nil, nil); return err }(),
		"it has no repos":                                     func() error { _, err := h.Repos(ctx); return err }(),
		"invalid character":                                   func() error { _, err := h.Repo(ctx, "o/r"); return err }(),
	} {
		var he *RepoHostError
		if err == nil || errors.As(err, &he) || !strings.Contains(err.Error(), "github's answer is not repo-host@1's: "+what) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestEachRepoHostRequestIsBounded(t *testing.T) {
	if RepoHostTimeout != 20*time.Second || RepoHostChecksTimeout != 120*time.Second || RepoHostChecksTimeout <= 30*time.Second {
		t.Errorf("the bounds: %s, checks %s (above the bridge's 30 s wait for a provider)", RepoHostTimeout, RepoHostChecksTimeout)
	}
	// the draft waits as long as agentd's and the provider's own call (120 s)
	if RepoHostDraftTimeout != 120*time.Second {
		t.Errorf("the draft's bound: %s", RepoHostDraftTimeout)
	}
	h := serveHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	h.Timeout, h.ChecksTimeout, h.DraftTimeout = 40*time.Millisecond, 80*time.Millisecond, 120*time.Millisecond
	if _, err := h.OpenChange(context.Background(), "o/r", "abox/x", "main", "t", "b"); err == nil || err.Error() != "repo-host@1 draft: no answer on "+h.Socket+" within 120ms" {
		t.Errorf("the draft, its own bound: %v", err)
	}
	if _, err := h.Credential(context.Background(), "o/r", "push", false); err == nil || !strings.HasSuffix(err.Error(), " within 40ms") {
		t.Errorf("a credential, the request's bound: %v", err)
	}
	start := time.Now()
	if _, err := h.Health(context.Background()); err == nil || err.Error() != "repo-host@1 health: no answer on "+h.Socket+" within 40ms" {
		t.Errorf("a host that does not answer: %v", err)
	}
	if _, err := h.Checks(context.Background(), nil, nil); err == nil || !strings.HasSuffix(err.Error(), " within 80ms") {
		t.Errorf("checks, its own bound: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the bounds took %s", took)
	}
	// nothing listening: said at once, naming the socket
	gone := &RepoHost{Socket: filepath.Join(contracttest.ShortDir(t), "none.sock")}
	if _, err := gone.Repos(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "repo-host@1 repo: no answer on "+gone.Socket+": dial unix "+gone.Socket) {
		t.Errorf("no socket: %v", err)
	}
}

// The credential as the refusals' subject: the provider's word (repo-host@1 revision 2), else the core's.
func TestCredentialSubject(t *testing.T) {
	long := strings.Repeat("x", 65)
	for in, want := range map[string]string{"The box's GitHub App": "The box's GitHub App", " The box's token ": "The box's token",
		"": "The box's credential", long: "The box's credential", "two\nlines": "The box's credential"} {
		if got := CredentialSubject(in); got != want {
			t.Errorf("CredentialSubject(%q) = %q, want %q", in, got, want)
		}
	}
}
