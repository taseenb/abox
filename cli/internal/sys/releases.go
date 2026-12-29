package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Releases downloads a release's files: only https from the release host or a local directory (no general client).
type Releases interface {
	Fetch(ctx context.Context, rawURL string, max int64, w io.Writer) error
	Latest(ctx context.Context, rawURL string) (string, error)
}

// a 404: the release or file is not there, or not there for a request without a token (private repository).
var ErrReleaseNotFound = errors.New("404 not found")

var ReleaseHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}

type OSReleases struct {
	Hosts  []string
	Client *http.Client
}

func IsLoopbackHost(host string) bool { return isLoopback(strings.ToLower(host)) }

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func checkReleaseURL(u *url.URL, hosts []string) error {
	if u.User != nil {
		return fmt.Errorf("refusing %s: a URL with credentials", redact(u))
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "":
		return fmt.Errorf("refusing %q: no host", u.String())
	case isLoopback(host) && (u.Scheme == "http" || u.Scheme == "https"):
		return nil
	case u.Scheme != "https":
		return fmt.Errorf("refusing %s: releases are downloaded over https only", redact(u))
	case u.Port() != "" && u.Port() != "443":
		return fmt.Errorf("refusing %s: it does not use the https port", redact(u))
	}
	for _, h := range hosts {
		if host == h {
			return nil
		}
	}
	return fmt.Errorf("refusing %s: %s is not a release host", redact(u), host)
}

// A download's first URL: https on an allowed host (default port, no credentials) or local; a redirect never leads
// into this machine or out of the list.
func checkRedirect(from, to *url.URL, hosts []string) error {
	if isLoopback(strings.ToLower(from.Hostname())) != isLoopback(strings.ToLower(to.Hostname())) {
		return fmt.Errorf("refusing the redirect to %s: it leads to a different kind of host than the download started on", redact(to))
	}
	return checkReleaseURL(to, hosts)
}

func redact(u *url.URL) string {
	c := *u
	c.User, c.RawQuery, c.Fragment = nil, "", ""
	return c.String()
}

func (r OSReleases) Fetch(ctx context.Context, rawURL string, max int64, w io.Writer) error {
	hosts := r.Hosts
	if hosts == nil {
		hosts = ReleaseHosts
	}
	first, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("refusing %q: it is not a URL", rawURL)
	}
	if err := checkReleaseURL(first, hosts); err != nil {
		return err
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	if r.Client != nil {
		c := *r.Client
		client = &c
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("refusing: too many redirects")
		}
		return checkRedirect(first, req.URL, hosts)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "abox")
	resp, err := client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return fmt.Errorf("cannot fetch %s: %w", redact(first), uerr.Err)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s answered %w", redact(first), ErrReleaseNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d %s", redact(first), resp.StatusCode, strings.ToLower(http.StatusText(resp.StatusCode)))
	}
	if resp.ContentLength > max {
		return fmt.Errorf("%s is more than %d bytes", redact(first), max)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, max+1))
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", redact(first), err)
	}
	if n > max {
		return fmt.Errorf("%s is more than %d bytes", redact(first), max)
	}
	return nil
}

func (r OSReleases) Latest(ctx context.Context, rawURL string) (string, error) {
	hosts := r.Hosts
	if hosts == nil {
		hosts = ReleaseHosts
	}
	first, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("refusing %q: it is not a URL", rawURL)
	}
	if err := checkReleaseURL(first, hosts); err != nil {
		return "", err
	}
	client := &http.Client{Timeout: time.Minute}
	if r.Client != nil {
		c := *r.Client
		client = &c
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "abox")
	resp, err := client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return "", fmt.Errorf("cannot reach %s: %w", redact(first), uerr.Err)
		}
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("%s did not redirect (it answered %w)", redact(first), ErrReleaseNotFound)
	}
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", fmt.Errorf("%s did not redirect (it answered %d)", redact(first), resp.StatusCode)
	}
	to, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("%s redirected to an address that cannot be used", redact(first))
	}
	if err := checkRedirect(first, to, hosts); err != nil {
		return "", err
	}
	return to.String(), nil
}

// GHReleases is Releases through gh as the caller (a private repository 404s without a token); two addresses only.
type GHReleases struct {
	Runner Runner
	FS     FS
}

func (g GHReleases) SignedIn(ctx context.Context) bool {
	res, err := g.Runner.Run(ctx, Cmd{Name: "gh", Args: []string{"auth", "status", "--hostname", "github.com"}, Quiet: true, Timeout: TimeoutTool})
	return err == nil && res.OK()
}

var ghName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ghRelease(rawURL string) (repo, tag, file string, err error) {
	refuse := fmt.Errorf("refusing %q: gh fetches only a release's files and its newest release, on github.com", rawURL)
	u, perr := url.Parse(rawURL)
	if perr != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", refuse
	}
	p := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	switch {
	case len(p) == 4 && p[2] == "releases" && p[3] == "latest":
	case len(p) == 6 && p[2] == "releases" && p[3] == "download" && ghName.MatchString(p[4]) && ghName.MatchString(p[5]):
		tag, file = p[4], p[5]
	default:
		return "", "", "", refuse
	}
	if !ghName.MatchString(p[0]) || !ghName.MatchString(p[1]) {
		return "", "", "", refuse
	}
	return "github.com/" + p[0] + "/" + p[1], tag, file, nil
}

func (g GHReleases) Fetch(ctx context.Context, rawURL string, max int64, w io.Writer) error {
	repo, tag, file, err := ghRelease(rawURL)
	if err != nil {
		return err
	}
	if tag == "" {
		return fmt.Errorf("refusing %s: it is not a release file", rawURL)
	}
	dir, err := g.FS.MkdirTemp("", "abox-release-*")
	if err != nil {
		return err
	}
	defer func() { _ = g.FS.RemoveAll(dir) }()
	what := "gh release download " + tag + " " + file
	if _, err := g.gh(ctx, what, 10*time.Minute, "release", "download", tag, "--repo", repo, "--pattern", file, "--dir", dir); err != nil {
		return err
	}
	f, err := g.FS.Open(filepath.Join(dir, file))
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	defer f.Close()
	n, err := io.Copy(w, io.LimitReader(f, max+1))
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if n > max {
		return fmt.Errorf("%s is more than %d bytes", rawURL, max)
	}
	return nil
}

func (g GHReleases) Latest(ctx context.Context, rawURL string) (string, error) {
	repo, tag, _, err := ghRelease(rawURL)
	if err != nil {
		return "", err
	}
	if tag != "" {
		return "", fmt.Errorf("refusing %s: it is not the newest release", rawURL)
	}
	out, err := g.gh(ctx, "gh release view", time.Minute, "release", "view", "--repo", repo, "--json", "tagName")
	if err != nil {
		return "", err
	}
	var v struct {
		TagName string `json:"tagName"`
	}
	if err := json.Unmarshal(out, &v); err != nil || !ghName.MatchString(v.TagName) {
		return "", errors.New("gh release view did not name the newest release's tag")
	}
	return "https://" + repo + "/releases/tag/" + v.TagName, nil
}

func (g GHReleases) gh(ctx context.Context, what string, timeout time.Duration, args ...string) ([]byte, error) {
	res, err := g.Runner.Run(ctx, Cmd{Name: "gh", Args: args, Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if !res.OK() {
		msg, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
		if msg == "" {
			msg = fmt.Sprintf("exit %d", res.ExitCode)
		}
		return nil, fmt.Errorf("%s: %s", what, msg)
	}
	return res.Stdout, nil
}
