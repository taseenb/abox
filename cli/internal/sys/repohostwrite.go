package sys

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/taseenb/abox/cli/internal/testhooks"
)

// The calls of repo-host@1 that only the git gateway makes (abox gateway serve, in agentd's account, a member of the
// provider's group): a git credential and a draft change. Root's CLI never asks a credential.

// GitCredential is credential's answer: the username and password of one network operation, never kept or logged.
type GitCredential struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	ExpiresAt string `json:"expires_at"`
}

// RemoteURL asks GET /repo/remote?slug=SLUG: the repository's https:// URL (the test build: http:// on loopback too).
func (h *RepoHost) RemoteURL(ctx context.Context, slug string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := h.get(ctx, "remote", "/repo/remote", url.Values{"slug": {slug}}, h.Timeout, &out); err != nil {
		return "", err
	}
	u, err := url.Parse(out.URL)
	if err != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" ||
		u.Scheme != "https" && !(testhooks.On && u.Scheme == "http" && loopbackHost(u.Hostname())) {
		return "", h.notOurs("remote", fmt.Sprintf("its url %q is not an https:// URL with no user", out.URL))
	}
	return out.URL, nil
}

func loopbackHost(host string) bool {
	a, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && a.IsLoopback()
}

// Credential asks POST /repo/credential: a credential for one fetch or push (use) of slug; renew mints a new one.
func (h *RepoHost) Credential(ctx context.Context, slug, use string, renew bool) (GitCredential, error) {
	in := map[string]any{"slug": slug, "use": use}
	if renew {
		in["renew"] = true
	}
	var out GitCredential
	if err := h.post(ctx, "credential", "/repo/credential", h.Timeout, in, &out); err != nil {
		return GitCredential{}, err
	}
	if out.Username == "" || out.Password == "" {
		return GitCredential{}, h.notOurs("credential", "it has no username or password")
	}
	return out, nil
}

// OpenChange asks POST /changes: a draft change from the pushed branch head into base; it answers the change's URL.
func (h *RepoHost) OpenChange(ctx context.Context, slug, head, base, title, body string) (string, error) {
	in := map[string]any{"slug": slug, "head": head, "base": base, "title": title, "body": body}
	var out struct {
		URL string `json:"url"`
	}
	bound := h.DraftTimeout
	if bound == 0 {
		bound = RepoHostDraftTimeout
	}
	if err := h.post(ctx, "draft", "/changes", bound, in, &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", h.notOurs("draft", "it names no url")
	}
	return out.URL, nil
}

// OpenChangeFor asks GET /changes?slug=SLUG&head=HEAD: the URL of the open change whose head is head ("" when
// there is none; the host answers one at most).
func (h *RepoHost) OpenChangeFor(ctx context.Context, slug, head string) (string, error) {
	var out struct {
		Changes []struct {
			URL   string `json:"url"`
			State string `json:"state"`
			Head  string `json:"head"`
		} `json:"changes"`
	}
	if err := h.get(ctx, "changes", "/changes", url.Values{"slug": {slug}, "head": {head}, "state": {"open"}}, h.Timeout, &out); err != nil {
		return "", err
	}
	if out.Changes == nil {
		return "", h.notOurs("changes", "it has no changes")
	}
	for _, c := range out.Changes {
		if c.State == "open" && c.Head == head && c.URL != "" {
			return c.URL, nil
		}
	}
	return "", nil
}

// post asks POST path with the JSON in, within bound (0: RepoHostTimeout), and decodes the 2xx answer into out; an
// error never holds the answer's body but the provider's own error text.
func (h *RepoHost) post(ctx context.Context, op, path string, bound time.Duration, in, out any) error {
	if bound == 0 {
		bound = RepoHostTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://repo-host"+path, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s %s: %v", RepoHostContract, op, err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := h.send(req, op, bound)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, repoHostAnswerMax+1))
	if err != nil || len(body) > repoHostAnswerMax {
		return fmt.Errorf("%s %s: the answer on %s could not be read", RepoHostContract, op, h.Socket)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return repoHostError(op, res.StatusCode, body)
	}
	if json.Unmarshal(body, out) != nil {
		return h.notOurs(op, "its answer is not the operation's JSON")
	}
	return nil
}
