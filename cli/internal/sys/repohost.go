package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The chassis's client of repo-host@1: the doctor, the repository wizard and abox auth read the code host as root on
// the provider's socket (/run/abox-svc/repo-host-1/ID.sock), never with a credential of their own; read operations
// only (the git gateway's credential and draft are repohostwrite.go's, never root's). Each call is one bounded
// HTTP/1.1 GET on its own connection. A non-2xx answer is a *RepoHostError; no answer
// at all is a plain error naming the socket.

const (
	RepoHostContract = "repo-host@1"
	// RepoHostFolder: the providers' sockets of repo-host@1 (ext.SvcFolder's), one at most (a single contract).
	RepoHostFolder = "/run/abox-svc/repo-host-1"
	// RepoHostTimeout bounds each request but Checks, the provider's own fresh diagnosis (RepoHostChecksTimeout),
	// and the draft (RepoHostDraftTimeout: the repo host can take a minute to open a change; agentd waits as long).
	RepoHostTimeout       = 20 * time.Second
	RepoHostChecksTimeout = 120 * time.Second
	RepoHostDraftTimeout  = 120 * time.Second
	// repoHostAnswerMax: the largest answer read (a long listing; a few files of 256 KiB each).
	repoHostAnswerMax = 16 << 20
	// repoHostErrorMax: the longest error text kept, in characters.
	repoHostErrorMax = 2000
)

// ErrNoRepoHost: no provider of repo-host@1 has its socket on the box (none installed, or its socket unit stopped).
var ErrNoRepoHost = errors.New("no repo host extension is installed (repo-host@1). Add one with sudo abox ext add ID")

// NoRepoHostError is ErrNoRepoHost in other words (the catalog's providers named, apply.RepoHostOf): errors.Is still
// finds ErrNoRepoHost.
func NoRepoHostError(words string) error { return noRepoHost(words) }

type noRepoHost string

func (e noRepoHost) Error() string { return string(e) }
func (e noRepoHost) Unwrap() error { return ErrNoRepoHost }

// RepoHost is the client of the provider of repo-host@1 (RepoHostOf finds its socket).
type RepoHost struct {
	Socket   string
	Provider string
	// Dial makes each connection (nil: a net.Dialer's); it is asked for "unix" and Socket.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Timeout, ChecksTimeout and DraftTimeout bound each request (0: RepoHostTimeout, RepoHostChecksTimeout and
	// RepoHostDraftTimeout).
	Timeout, ChecksTimeout, DraftTimeout time.Duration
}

// RepoHostOf answers the client of the one socket in RepoHostFolder; ErrNoRepoHost when there is none.
func RepoHostOf(f FS, root string) (*RepoHost, error) {
	dir := root + RepoHostFolder
	if testhooks.On {
		// the test build follows a link to the folder (a socket path holds 103 bytes at most on macOS)
		if target, err := f.Readlink(dir); err == nil && filepath.IsAbs(target) {
			dir = target
		}
	}
	entries, err := f.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoRepoHost
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", dir, err)
	}
	var found []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".sock"); ok && e.Type()&fs.ModeSocket != 0 {
			found = append(found, id)
		}
	}
	switch len(found) {
	case 0:
		return nil, ErrNoRepoHost
	case 1:
		return &RepoHost{Socket: dir + "/" + found[0] + ".sock", Provider: found[0]}, nil
	}
	return nil, fmt.Errorf("%s has the sockets of several providers (%s), and repo-host@1 allows only one", dir, strings.Join(found, ", "))
}

// RepoHostError is a non-2xx answer: the provider's HostErrorBody (contracts/trigger@1/types.ts), or one with no kind.
type RepoHostError struct {
	Op     string
	Status int
	// Kind: "auth", "rate", "transient" or "refused" (an unknown kind reads as its status's); "" for none.
	Kind string
	// Text: HostErrorBody's error, else "repo-host@1 OP: the provider answered STATUS".
	Text string
	// Hint: HostErrorBody's hint, shown as it is; "" for none.
	Hint       string
	RetryAfter time.Duration
}

func (e *RepoHostError) Error() string { return e.Text }

// RepoHostAnswered: err is the provider's own answer (a *RepoHostError with a kind), not the plumbing.
func RepoHostAnswered(err error) bool {
	var e *RepoHostError
	return errors.As(err, &e) && e.Kind != ""
}

// RepoHostWords: what the admin reads of err: a *RepoHostError's hint when it has one, else the error's text.
func RepoHostWords(err error) string {
	var e *RepoHostError
	if errors.As(err, &e) && e.Hint != "" {
		return e.Hint
	}
	return err.Error()
}

// HostHealth is health's answer: auth (a word shown as given, such as "app" or "token"), identity, commit author, repositories it cannot serve now.
type HostHealth struct {
	Status      string            `json:"status"`
	Auth        string            `json:"auth"`
	Login       string            `json:"login"`
	Author      CommitAuthor      `json:"author"`
	Unavailable map[string]string `json:"unavailable"`
	// Words: what the host calls a change (nil: the neutral "change").
	Words *HostWords `json:"words,omitempty"`
}

// HostWords is health's words: what the host calls a change, one and several, and a short word.
type HostWords struct {
	Change  string `json:"change"`
	Changes string `json:"changes"`
	Short   string `json:"short,omitempty"`
}

// CommitAuthor: who the agents' commits are written by.
type CommitAuthor struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// RepoList is repos' answer; Truncated when the listing stopped at its page limit.
type RepoList struct {
	Repos     []RepoSummary `json:"repos"`
	Truncated bool          `json:"truncated,omitempty"`
	Notes     []string      `json:"notes,omitempty"`
}

// RepoSummary is one repository of the listing.
type RepoSummary struct {
	Slug          string `json:"slug"`
	DefaultBranch string `json:"default_branch"`
	CanPush       bool   `json:"can_push"`
	Private       bool   `json:"private"`
}

// RepoState is repo's answer (Private nil when the repository does not exist or the host did not say).
type RepoState struct {
	Slug          string `json:"slug"`
	Exists        bool   `json:"exists"`
	DefaultBranch string `json:"default_branch"`
	CanPush       bool   `json:"can_push"`
	Private       *bool  `json:"private,omitempty"`
}

// AccessVerdict is one question of access' answer: OK, or not and Why (one sentence that names the fix); OK with Why
// "not checked" when the host could not tell.
type AccessVerdict struct {
	OK  bool   `json:"ok"`
	Why string `json:"why,omitempty"`
}

// RepoAccess is access' answer: whether the box can push to the repository and (asked with change) open a change
// there, who the credential acts as, its kind (the provider's word, e.g. "app", "classic", "fine-grained": shown, never
// switched on) and (revision 2) the credential as a sentence's subject, in the provider's words ("The box's token"; a
// revision-1 provider has none: CredentialSubject).
type RepoAccess struct {
	Push       AccessVerdict  `json:"push"`
	Change     *AccessVerdict `json:"change,omitempty"`
	Login      string         `json:"login"`
	Kind       string         `json:"kind"`
	Credential string         `json:"credential,omitempty"`
}

// credentialSubjectMax: the longest credential word the core repeats (the contract's 64 characters).
const credentialSubjectMax = 64

// CredentialSubject is the credential as the refusals' subject: the provider's word (revision 2), else, from a
// revision-1 provider or a word that is empty, longer than 64 characters or not one printable line, "The box's
// credential".
func CredentialSubject(credential string) string {
	w := strings.TrimSpace(credential)
	if w == "" || utf8.RuneCountInString(w) > credentialSubjectMax || strings.IndexFunc(w, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return "The box's credential"
	}
	return w
}

// ErrNoAccessRead: the host answered 404 to access, which the contract makes optional; the caller reads Repo's CanPush.
var ErrNoAccessRead = errors.New(RepoHostContract + " access: the provider does not offer it")

// RepoFiles is files' answer: root entries and each asked file's text (at most 256 KiB, else left out).
type RepoFiles struct {
	Empty bool        `json:"empty"`
	Root  []RootEntry `json:"root"`
	Files []RepoFile  `json:"files"`
}

// RootEntry is one entry of a repository's root: its name and type ("file", "dir", "symlink", "submodule").
type RootEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// RepoFile is one file's text.
type RepoFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// HostCheck is one row of checks' answer, printed as given; level "ok", "warn" or "fail". Revision 2: About says what
// the row is about (CheckAboutCredential, CheckAboutAccess, "" neither) and Repo names an access row's repository; the
// host view keeps rows by them alone (a revision-1 provider's rows: none).
type HostCheck struct {
	Name  string `json:"name"`
	Level string `json:"level"`
	Text  string `json:"text"`
	About string `json:"about,omitempty"`
	Repo  string `json:"repo,omitempty"`
}

// A check row's subject (HostCheck.About).
const (
	CheckAboutCredential = "credential"
	CheckAboutAccess     = "access"
)

// Health asks GET /health: what the host knows already (no call to the code host).
func (h *RepoHost) Health(ctx context.Context) (HostHealth, error) {
	var out HostHealth
	if err := h.get(ctx, "health", "/health", nil, h.Timeout, &out); err != nil {
		return HostHealth{}, err
	}
	if out.Status != "ok" {
		return HostHealth{}, h.notOurs("health", fmt.Sprintf("its status is %q, not \"ok\"", out.Status))
	}
	return out, nil
}

// Repos asks GET /repos: the repositories the host's credential serves (the wizard's candidates).
func (h *RepoHost) Repos(ctx context.Context) (RepoList, error) {
	var out RepoList
	if err := h.get(ctx, "repo", "/repos", nil, h.Timeout, &out); err != nil {
		return RepoList{}, err
	}
	if out.Repos == nil {
		return RepoList{}, h.notOurs("repo", "it has no repos")
	}
	return out, nil
}

// Repo asks GET /repo?slug=SLUG: the repository as the host sees it.
func (h *RepoHost) Repo(ctx context.Context, slug string) (RepoState, error) {
	var out RepoState
	if err := h.get(ctx, "repo", "/repo", url.Values{"slug": {slug}}, h.Timeout, &out); err != nil {
		return RepoState{}, err
	}
	if out.Slug == "" {
		return RepoState{}, h.notOurs("repo", "it names no repository")
	}
	return out, nil
}

// Access asks GET /repo/access?slug=SLUG(&change=1): whether the box can push to the repository (and open a change
// there). A 404 is ErrNoAccessRead: the host has no such read.
func (h *RepoHost) Access(ctx context.Context, slug string, change bool) (RepoAccess, error) {
	q := url.Values{"slug": {slug}}
	if change {
		q.Set("change", "1")
	}
	var out RepoAccess
	if err := h.get(ctx, "access", "/repo/access", q, h.Timeout, &out); err != nil {
		var e *RepoHostError
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			return RepoAccess{}, ErrNoAccessRead
		}
		return RepoAccess{}, err
	}
	if out.Kind == "" {
		return RepoAccess{}, h.notOurs("access", "it names no kind")
	}
	if change && out.Change == nil {
		return RepoAccess{}, h.notOurs("access", "it has no change verdict")
	}
	return out, nil
}

// Remote asks GET /repo/remote?slug=SLUG: the host name of the repository's https:// clone URL.
func (h *RepoHost) Remote(ctx context.Context, slug string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := h.get(ctx, "remote", "/repo/remote", url.Values{"slug": {slug}}, h.Timeout, &out); err != nil {
		return "", err
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return "", h.notOurs("remote", fmt.Sprintf("its url %q is not an https:// URL with no user", out.URL))
	}
	return strings.ToLower(u.Hostname()), nil
}

// Files asks GET /repo/files?slug=SLUG&names=A&names=B: the repository's root and the files named.
func (h *RepoHost) Files(ctx context.Context, slug string, names []string) (RepoFiles, error) {
	q := url.Values{"slug": {slug}}
	if len(names) > 0 {
		q["names"] = names
	}
	var out RepoFiles
	if err := h.get(ctx, "repo", "/repo/files", q, h.Timeout, &out); err != nil {
		return RepoFiles{}, err
	}
	return out, nil
}

// Checks asks GET /checks?repos=A&managed=B: the provider's own fresh diagnosis of its credential and repositories.
func (h *RepoHost) Checks(ctx context.Context, repos, managed []string) ([]HostCheck, error) {
	q := url.Values{}
	if len(repos) > 0 {
		q["repos"] = repos
	}
	if len(managed) > 0 {
		q["managed"] = managed
	}
	bound := h.ChecksTimeout
	if bound == 0 {
		bound = RepoHostChecksTimeout
	}
	var out struct {
		Checks []HostCheck `json:"checks"`
	}
	if err := h.get(ctx, "checks", "/checks", q, bound, &out); err != nil {
		return nil, err
	}
	if out.Checks == nil {
		return nil, h.notOurs("checks", "it has no checks")
	}
	for i, c := range out.Checks {
		if c.Name == "" || c.Level != "ok" && c.Level != "warn" && c.Level != "fail" {
			return nil, h.notOurs("checks", fmt.Sprintf("checks[%d] is %q at level %q (ok, warn or fail)", i, c.Name, c.Level))
		}
	}
	return out.Checks, nil
}

// get asks GET path?query on the socket within bound (0: the default) and decodes the 2xx answer into out.
func (h *RepoHost) get(ctx context.Context, op, path string, query url.Values, bound time.Duration, out any) error {
	if bound == 0 {
		bound = RepoHostTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://repo-host"+target, nil)
	if err != nil {
		return fmt.Errorf("%s %s: %v", RepoHostContract, op, err)
	}
	res, err := h.send(req, op, bound)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, repoHostAnswerMax+1))
	switch {
	case err != nil && errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s %s: the answer on %s did not end within %s", RepoHostContract, op, h.Socket, bound)
	case err != nil:
		return fmt.Errorf("%s %s: the answer on %s could not be read: %v", RepoHostContract, op, h.Socket, err)
	case len(body) > repoHostAnswerMax:
		return fmt.Errorf("%s %s: the answer is larger than %d MiB", RepoHostContract, op, repoHostAnswerMax>>20)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return repoHostError(op, res.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return h.notOurs(op, err.Error())
	}
	return nil
}

// send sends req (get's or post's, its context bound) on the socket; an error says there was no answer within bound or
// why. The caller reads and closes the answer's body.
func (h *RepoHost) send(req *http.Request, op string, bound time.Duration) (*http.Response, error) {
	dial := h.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "unix", h.Socket) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s %s: no answer on %s within %s", RepoHostContract, op, h.Socket, bound)
		}
		// url.Error names the URL, which is no place: keep the cause alone
		if cause := errors.Unwrap(err); cause != nil {
			err = cause
		}
		return nil, fmt.Errorf("%s %s: no answer on %s: %v", RepoHostContract, op, h.Socket, err)
	}
	return res, nil
}

// notOurs: a 2xx answer that is not the contract's.
func (h *RepoHost) notOurs(op, why string) error {
	return fmt.Errorf("%s %s: %s's answer is not %s's: %s", RepoHostContract, op, h.who(), RepoHostContract, why)
}

func (h *RepoHost) who() string {
	if h.Provider != "" {
		return h.Provider
	}
	return "the provider"
}

// repoHostError reads an error answer's HostErrorBody.
func repoHostError(op string, status int, body []byte) *RepoHostError {
	e := &RepoHostError{Op: RepoHostContract + " " + op, Status: status}
	var b struct {
		Error      string   `json:"error"`
		Kind       string   `json:"kind"`
		Hint       string   `json:"hint"`
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &b) != nil || b.Error == "" {
		e.Text = fmt.Sprintf("%s: the provider answered %d", e.Op, status)
		return e
	}
	e.Text, e.Hint = cutText(b.Error), cutText(b.Hint)
	switch b.Kind {
	case "", "auth", "rate", "transient", "refused":
		e.Kind = b.Kind
	default:
		e.Kind = kindOfStatus(status)
	}
	if b.RetryAfter != nil && *b.RetryAfter > 0 && *b.RetryAfter < 1e6 {
		e.RetryAfter = time.Duration(*b.RetryAfter * float64(time.Second))
	}
	return e
}

// HealthFailure reads the error answer of a contract's /health: its Kind only when the answer is the contract's own (an
// error body whose kind has this status), "" for any other (a bare 503).
func HealthFailure(status int, body []byte) *RepoHostError {
	e := repoHostError("health", status, body)
	if e.Kind != kindOfStatus(status) {
		e.Kind = ""
	}
	return e
}

// HostAway: the provider answered, but its host did not (or limits it for now): it asks again by itself.
func (e *RepoHostError) HostAway() bool { return e.Kind == "transient" || e.Kind == "rate" }

// kindOfStatus: the kind an answer's status says (repo-host@1's clients read an unknown kind so).
func kindOfStatus(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "auth"
	case status == http.StatusTooManyRequests:
		return "rate"
	case status >= 500:
		return "transient"
	}
	return "refused"
}

// cutText: s at most repoHostErrorMax characters (a cut one ends with …).
func cutText(s string) string {
	if utf8.RuneCountInString(s) <= repoHostErrorMax {
		return s
	}
	return string([]rune(s)[:repoHostErrorMax]) + "…"
}
