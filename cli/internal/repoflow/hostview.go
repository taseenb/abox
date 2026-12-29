package repoflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/render"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's connection to its repo host, as the host's own command shows it: the mode, who the box acts as, the
// credential's state, and one row per configured repository. The rows are the doctor's access rows (the provider's
// `checks` read, each kept by its about and repo: repo-host@1 revision 2), so their reasons and links are the
// provider's own words.

// HostStatus is the view: Connected false when no credential the configured mode uses is sealed (then only Setup).
type HostStatus struct {
	Host       string    `json:"host"`
	Title      string    `json:"title"`
	Connected  bool      `json:"connected"`
	Mode       string    `json:"mode,omitempty"`
	Login      string    `json:"login,omitempty"`
	Credential *HostCred `json:"credential,omitempty"`
	Repos      []HostRow `json:"repos"`
	Setup      string    `json:"setup,omitempty"`

	noRepos bool // the configuration names no repository
}

// HostCred: the credential the mode uses, and its state: sealed, missing, or refused (Why: the host's words).
type HostCred struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// HostRow: one repository's access row (level ok, warn or fail); Slug "" for a row about the rest (not checked).
type HostRow struct {
	Slug  string `json:"slug"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

func (s *HostStatus) Human(w io.Writer, _ *render.Renderer) {
	if !s.Connected {
		fmt.Fprintf(w, "%s: not connected yet. Run %s.\n", s.Title, s.Setup)
		return
	}
	head := s.Title
	if s.Mode != "" {
		head += ": " + s.Mode + " mode"
	}
	if s.Login != "" {
		head += ", acting as " + render.Safe(s.Login)
	}
	fmt.Fprintln(w, head)
	width := 0
	if s.Credential != nil {
		width = len(s.Credential.Name)
	}
	for _, r := range s.Repos {
		width = max(width, len(r.Slug))
	}
	if c := s.Credential; c != nil {
		cred := c.State
		if c.Why != "" {
			cred += ": " + c.Why
		}
		fmt.Fprintf(w, "  %s %-*s  %s\n", mark(cmpOr(map[string]string{"sealed": "ok"}[c.State], "fail")), width, c.Name, render.Line(cred))
	}
	if s.noRepos {
		fmt.Fprintln(w, "  No repository yet. Run sudo abox repos add OWNER/REPO.")
	}
	for _, r := range s.Repos {
		fmt.Fprintf(w, "  %s %-*s  %s\n", mark(r.Level), width, r.Slug, render.Line(r.Text))
	}
}

func mark(level string) string {
	switch level {
	case "ok":
		return "✓"
	case "warn":
		return "!"
	}
	return "✗"
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// hostCredential: the credential of provider's extension that the configured options use, whether it is sealed, and
// the command that connects the box (its declared setup's command, else the credential's seal command).
func hostCredential(e *flow.Env, p box.Paths, provider string) (name string, sealed bool, setup string) {
	cfg := apply.ProviderConfig(e.FS, e.Getenv, p, nil, nil)
	uses, _ := engine.CredentialUses(e.FS, p, cfg)
	if c := installedManifest(e, p, provider).SetupCommand(); c != "" {
		setup = "sudo abox " + c
	}
	for _, n := range slices.Sorted(maps.Keys(uses)) {
		u := uses[n]
		if u.Owner != provider || u.NotUsed != "" {
			continue
		}
		name, setup = n, cmpOr(setup, u.Seal)
		if e.HasCred(p, n) {
			return n, true, setup
		}
	}
	return name, false, setup
}

// installedManifest: extension id's manifest as the box recorded it at install, nil when it is not installed.
func installedManifest(e *flow.Env, p box.Paths, id string) *ext.Manifest {
	data, err := e.FS.ReadFile(p.Instance)
	if err != nil {
		return nil
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil
	}
	state, err := ext.StateOf(in)
	if inst, ok := state[id]; err == nil && ok {
		return ext.RecordedOr(inst, nil)
	}
	return nil
}

// HostView reads the view as root: the repo host's health and its own rows for the configured repositories.
func HostView(ctx context.Context, e *flow.Env, p box.Paths) (*HostStatus, error) {
	h, err := repoHost(e, p)
	if err != nil {
		if errors.Is(err, sys.ErrNoRepoHost) {
			return nil, errors.New(noRepoHost(e, p))
		}
		return nil, err
	}
	s := &HostStatus{Host: h.Provider, Title: apply.HostTitle(e.FS, p, h.Provider), Repos: []HostRow{}}
	name, sealed, setup := hostCredential(e, p, h.Provider)
	s.Setup = setup
	if name != "" && !sealed {
		return s, nil
	}
	// a host whose configured options use no credential is connected: its view has no credential row
	s.Connected = true
	if name != "" {
		s.Credential = &HostCred{Name: name, State: "sealed"}
		// until health says the mode: the one the configured credential is for (its manifest's `when`)
		if m := installedManifest(e, p, h.Provider); m != nil {
			s.Mode = m.Credentials[name].When["auth"]
		}
	}
	cfg := apply.ProviderConfig(e.FS, e.Getenv, p, nil, nil)
	// the mode is health's auth (repo-host@1 revision 2), the rows are kept by what they say they are about
	health, err := h.Health(ctx)
	if err != nil {
		return s, s.failed(err)
	}
	s.Mode, s.Login = health.Auth, health.Login
	slugs := cfg.RepoSlugs()
	s.noRepos = len(slugs) == 0
	rows, err := h.Checks(ctx, slugs, slugs)
	if err != nil {
		return s, s.failed(err)
	}
	for _, c := range rows {
		switch c.About {
		case sys.CheckAboutCredential:
			if c.Level == "fail" {
				s.refuse(c.Text)
			}
		case sys.CheckAboutAccess:
			s.Repos = append(s.Repos, HostRow{Slug: c.Repo, Level: c.Level, Text: c.Text})
		}
	}
	return s, nil
}

// failed: a credential the host refuses is the view's state; a host that is away says nothing of it, so the view keeps what
// it knows, with the reason as its one row. The plumbing's failure is the command's error.
func (s *HostStatus) failed(err error) error {
	var he *sys.RepoHostError
	switch {
	case !sys.RepoHostAnswered(err) || !errors.As(err, &he):
	case he.Kind == "auth":
		s.refuse(sys.RepoHostWords(err))
		return nil
	case he.HostAway():
		s.Repos = []HostRow{{Level: "warn", Text: "not checked: " + sys.RepoHostWords(err)}}
		return nil
	}
	return fmt.Errorf("%s did not answer (%s). Run sudo abox doctor", s.Title, sys.RepoHostWords(err))
}

// refuse marks the credential refused, why; a host whose options use no credential gets the row, named by the host.
func (s *HostStatus) refuse(why string) {
	if s.Credential == nil {
		s.Credential = &HostCred{Name: s.Host}
	}
	s.Credential.State, s.Credential.Why = "refused", why
}
