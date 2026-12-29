package repoflow

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/engine"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A repository's values: `secret put|remove`, the repos add wizard and secret.put|remove all run this code. A value
// applies at once under the apply lock, never through `config sync`.

type Values struct {
	e *flow.Env
	p box.Paths
	b *apply.Box
	// Adding: the repository is being added (repos add sets its values on the way to the apply that adds it), so Put
	// writes no warning that it is not one of this box's repositories yet.
	Adding bool
}

// notYetWords: Put's warning for a repository that is not one of this box's yet (its slug twice).
var notYetWords = "%s is not one of this box's repositories yet, so its values wait for it. Run sudo abox repos add %s"

func OpenValues(ctx context.Context, e *flow.Env) (*Values, error) {
	p, err := e.BoxPaths(ctx, true)
	if err != nil {
		return nil, err
	}
	return &Values{e: e, p: p, b: apply.New(ctx, e.Session, p, e.IsRoot != nil && e.IsRoot())}, nil
}

func (s *Values) Records() ([]box.RepoSecret, error) {
	data, err := s.e.FS.ReadFile(s.p.Instance)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", s.p.Instance, err)
	}
	in, err := box.ReadInstance(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.p.Instance, err)
	}
	return in.RepoSecrets, nil
}

func (s *Values) Reserved() map[string]string {
	out := map[string]string{}
	envs := []string{box.ProviderEnvFile(s.p)}
	for _, id := range box.HarnessIDs() {
		envs = append(envs, box.HarnessProviderEnvFile(s.p, id))
	}
	for _, env := range envs {
		if data, err := s.e.FS.ReadFile(env); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					out[f[0]] = "a provider's key"
				}
			}
		}
	}
	if in, err := box.LoadInstance(s.e.FS, s.p.Instance); err == nil {
		if state, err := ext.StateOf(in); err == nil {
			for _, id := range state.IDs() {
				if a := state[id].All().Agents; a != nil {
					for k := range a.Env {
						out[k] = "the " + id + " extension"
					}
				}
			}
		}
	}
	return out
}

func (s *Values) lock(ctx context.Context) (*sys.ApplyLock, error) {
	return sys.AcquireApplyLock(ctx, s.p.Etc, s.e.Getenv, engine.ApplyLockWait)
}

type PutResult struct {
	Repo           string     `json:"repo"`
	Put            []PutValue `json:"put"`
	Skipped        []Skipped  `json:"skipped"`
	Warnings       []string   `json:"warnings"`
	ProxyRestarted bool       `json:"proxy_restarted"`
}

type PutValue struct {
	Name     string   `json:"name"`
	Class    string   `json:"class"`
	Hosts    []string `json:"hosts,omitempty"`
	Replaced bool     `json:"replaced"`
	Masked   bool     `json:"masked"`
}

type Skipped struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Put checks all values first, seals, records and writes them, then updates their users; refusals are in the error.
func (s *Values) Put(ctx context.Context, slug string, specs []Spec, values []secret.Secret) (*PutResult, error) {
	res := &PutResult{Put: []PutValue{}, Skipped: []Skipped{}, Warnings: []string{}}
	if err := s.e.Audited(ctx, "secret.put", PutAudit(slug, specs), func() error {
		return s.put(ctx, res, slug, specs, values)
	}); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Values) put(ctx context.Context, res *PutResult, slug string, specs []Spec, values []secret.Secret) error {
	if !box.ValidRepoSlug(slug) {
		return flow.Usagef("%q is not a valid repository name. Write it as OWNER/REPO", slug)
	}
	slug = s.canonical(ctx, slug)
	res.Repo = slug
	reserved := s.Reserved()
	// in a batch a reserved name is skipped and said: the client cannot know the box's names
	if len(specs) > 1 {
		var keptSpecs []Spec
		var keptValues []secret.Secret
		for i, sp := range specs {
			if who, ok := reserved[sp.Name]; ok {
				fmt.Fprintf(sys.DetailsOf(s.e.Out), "   skipped %s: %s is reserved on this box, because %s sets it\n", sp.Name, sp.Name, who)
				res.Skipped = append(res.Skipped, Skipped{Name: sp.Name, Why: fmt.Sprintf("%s is reserved on this box, because %s sets it", sp.Name, who)})
				continue
			}
			keptSpecs, keptValues = append(keptSpecs, sp), append(keptValues, values[i])
		}
		if len(keptSpecs) == 0 {
			return errors.New("every value is reserved on this box, so nothing was changed")
		}
		specs, values = keptSpecs, keptValues
	}
	var bad []string
	seen := map[string]bool{}
	for i, sp := range specs {
		if seen[sp.Name] {
			bad = append(bad, sp.Name+": given twice")
		}
		seen[sp.Name] = true
		bad = append(bad, CheckSpec(sp, values[i], reserved)...)
	}
	if len(bad) > 0 {
		fmt.Fprintln(s.e.Err, "abox: "+strings.Join(bad, "\nabox: "))
		return &Refusal{Problems: bad}
	}
	// a credential-shaped plain value or a secret bound to the repo host's domain warns, every time
	domain := ""
	for _, sp := range specs {
		if sp.Class == box.ClassSecret && len(sp.Hosts) > 0 {
			domain = s.hostDomain(ctx, slug)
			break
		}
	}
	for i, sp := range specs {
		var onHost []string
		for _, h := range sp.Hosts {
			if box.WithinHost(h, domain) {
				onHost = append(onHost, h)
			}
		}
		switch {
		case sp.Class == box.ClassPlain && box.CredentialShaped(sys.PlainText(values[i])):
			s.warn(res, "%s", box.CredentialValueWarning(sp.Name, "is a plain value that looks like a credential"))
		case sp.Class == box.ClassSecret && len(onHost) > 0:
			s.warn(res, "%s", box.CredentialValueWarning(sp.Name, "is bound to the repo host ("+strings.Join(onHost, ", ")+")"))
		}
	}
	lock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	recs, err := s.Records()
	if err != nil {
		return err
	}
	env, err := s.envValues(slug)
	if err != nil {
		return err
	}
	// every secret is sealed first, to a staged file beside its credential (under the credential's own name, which
	// systemd checks on load): a value that cannot be sealed leaves everything as it was
	staged := map[int]string{}
	defer func() {
		for _, f := range staged {
			s.b.Store.Discard(f)
		}
	}()
	for i, sp := range specs {
		if sp.Class != box.ClassSecret {
			continue
		}
		cred := box.RepoSecretCredential(slug, sp.Name)
		f, err := s.b.Store.Stage(cred, "."+filepath.Base(s.b.Store.File(cred)), values[i])
		if err != nil {
			return fmt.Errorf("%w (%s), so nothing was changed", err, sp.Name)
		}
		staged[i] = f
	}
	now := s.now()
	for i, sp := range specs {
		old, _ := findValue(recs, slug, sp.Name)
		rec := box.RepoSecret{Repo: slug, Name: sp.Name, Class: sp.Class, CreatedAt: old.CreatedAt, UpdatedAt: now}
		if rec.CreatedAt == "" {
			rec.CreatedAt = now
		}
		switch sp.Class {
		case box.ClassSecret:
			rec.Credential, rec.Hosts = box.RepoSecretCredential(slug, sp.Name), sp.Hosts
			err := s.b.Store.Commit(rec.Credential, staged[i])
			delete(staged, i)
			if err != nil {
				return err
			}
			rec.Placeholder = old.Placeholder
			if old.Class != box.ClassSecret || rec.Placeholder == "" {
				prefix := ""
				if svc, ok := box.SecretServiceFor(sp.Name); ok {
					prefix = svc.Prefix
				}
				if rec.Placeholder, err = box.NewPlaceholder(prefix, rand.Reader); err != nil {
					return err
				}
			}
			env[sp.Name] = rec.Placeholder
		case box.ClassPlain:
			if old.Class == box.ClassSecret {
				if err := s.b.Store.Remove(old.Credential); err != nil {
					return err
				}
			}
			env[sp.Name] = sys.PlainText(values[i])
		}
		if err := s.b.Record(func(in *box.Instance) error { in.SetRepoSecret(rec); return nil }); err != nil {
			return err
		}
		s.said(slug, sp, old.Class, values[i])
		res.Put = append(res.Put, PutValue{Name: sp.Name, Class: sp.Class, Hosts: rec.Hosts, Replaced: old.Class != "",
			Masked: sp.Class == box.ClassSecret || utf8.RuneCountInString(sys.PlainText(values[i])) >= minMasked})
	}
	envChanged, err := s.writeEnv(slug, env)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(specs, func(sp Spec) bool { return sp.Class == box.ClassSecret }) {
		fmt.Fprintln(sys.DetailsOf(s.e.Out), "   during a run, the agents can use a secret on its hosts. Use test or sandbox keys, never production ones")
	}
	s.warnings(ctx, res, slug)
	secretChanged := false
	for _, sp := range specs {
		old, _ := findValue(recs, slug, sp.Name)
		secretChanged = secretChanged || sp.Class == box.ClassSecret || old.Class == box.ClassSecret
	}
	res.ProxyRestarted = secretChanged
	return s.converge(ctx, slug, secretChanged, envChanged)
}

type Refusal struct{ Problems []string }

func (r *Refusal) Error() string { return "nothing was changed" }

func (s *Values) warn(res *PutResult, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	fmt.Fprintln(s.e.Err, "abox: warning: "+line)
	if res != nil {
		res.Warnings = append(res.Warnings, line)
	}
}

// minMasked: shorter plain values are not masked (runner MIN_MASKED): they would mask their letters everywhere.
const minMasked = 8

func (s *Values) said(slug string, sp Spec, was string, value secret.Secret) {
	verb := "set"
	if was != "" {
		verb = "replaced"
	}
	if sp.Class == box.ClassSecret {
		fmt.Fprintf(sys.DetailsOf(s.e.Out), "   %s secret %s for %s. The repository's applications see a placeholder, and the value goes only to %s\n",
			verb, sp.Name, slug, strings.Join(sp.Hosts, ", "))
		return
	}
	if utf8.RuneCountInString(sys.PlainText(value)) < minMasked {
		fmt.Fprintf(sys.DetailsOf(s.e.Out), "   %s %s for %s as a plain value. The agents can read it. abox does not mask it in what it publishes, because it is under %d characters\n", verb, sp.Name, slug, minMasked)
		return
	}
	fmt.Fprintf(sys.DetailsOf(s.e.Out), "   %s %s for %s as a plain value. The agents can read it, and abox masks it in what it publishes\n", verb, sp.Name, slug)
}

func (s *Values) warnings(ctx context.Context, res *PutResult, slug string) {
	data, err := s.e.FS.ReadFile(s.p.ConfigDeployed)
	if err != nil {
		return
	}
	doc, err := box.ParseDoc(data)
	if err != nil {
		return
	}
	cfg := box.ConfigFrom(doc)
	slugs := cfg.EnabledRepoSlugs()
	if !s.Adding && !slices.ContainsFunc(append(cfg.RepoSlugs(), s.adminSlugs(ctx)...), func(r string) bool { return strings.EqualFold(r, slug) }) {
		s.warn(res, notYetWords, slug, slug)
	}
	public, private := box.VisibilityMix(slugs, apply.KnownVisibility(s.e.FS, s.p))
	if len(public) > 0 && len(private) > 0 {
		s.warn(res, "%s Public: %s; private: %s.", box.VisibilityWarning, strings.Join(public, ", "), strings.Join(private, ", "))
	}
}

func (s *Values) adminSlugs(ctx context.Context) []string {
	a, err := s.e.Admin(ctx, s.p)
	if err != nil {
		return nil
	}
	return apply.ReadConfig(s.e.FS, a.File).RepoSlugs()
}

// hostDomain: the host of the repo host's remote URL for slug; "" with no repo host or no answer.
func (s *Values) hostDomain(ctx context.Context, slug string) string {
	h, err := repoHost(s.e, s.p)
	if err != nil {
		return ""
	}
	domain, _ := h.Remote(ctx, slug)
	return domain
}

func (s *Values) canonical(ctx context.Context, slug string) string {
	var known []string
	if recs, err := s.Records(); err == nil {
		for _, r := range recs {
			known = append(known, r.Repo)
		}
	}
	known = append(known, apply.ReadConfig(s.e.FS, s.p.ConfigDeployed).RepoSlugs()...)
	known = append(known, s.adminSlugs(ctx)...)
	for _, k := range known {
		if strings.EqualFold(k, slug) {
			return k
		}
	}
	return slug
}

type RemoveResult struct {
	Repo           string   `json:"repo"`
	Removed        []string `json:"removed"`
	ProxyRestarted bool     `json:"proxy_restarted"`
}

func (s *Values) Remove(ctx context.Context, slug string, names []string) (*RemoveResult, error) {
	res := &RemoveResult{Removed: []string{}}
	if err := s.e.Audited(ctx, "secret.remove", RemoveAudit(slug, names), func() error {
		return s.remove(ctx, res, slug, names)
	}); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Values) remove(ctx context.Context, res *RemoveResult, slug string, names []string) error {
	slug = s.canonical(ctx, slug)
	res.Repo = slug
	lock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer lock.Release()
	recs, err := s.Records()
	if err != nil {
		return err
	}
	if names == nil {
		for _, r := range recs {
			if r.Repo == slug {
				names = append(names, r.Name)
			}
		}
		if len(names) == 0 {
			return fmt.Errorf("%s has no value. Run abox secret list to see the values", slug)
		}
	}
	for _, n := range names {
		if _, ok := findValue(recs, slug, n); !ok {
			return fmt.Errorf("%s has no value %s. Run abox secret list %s to see its values", slug, n, slug)
		}
	}
	env, err := s.envValues(slug)
	if err != nil {
		return err
	}
	for _, n := range names {
		rec, _ := findValue(recs, slug, n)
		if rec.Class == box.ClassSecret && rec.Credential != "" {
			if err := s.b.Store.Remove(rec.Credential); err != nil {
				return err
			}
		}
		if err := s.b.Record(func(in *box.Instance) error { in.RemoveRepoSecret(slug, n); return nil }); err != nil {
			return err
		}
		delete(env, n)
		fmt.Fprintf(sys.DetailsOf(s.e.Out), "   removed %s from %s\n", n, slug)
		res.Removed = append(res.Removed, n)
	}
	envChanged, err := s.writeEnv(slug, env)
	if err != nil {
		return err
	}
	secretChanged := false
	for _, n := range names {
		rec, _ := findValue(recs, slug, n)
		secretChanged = secretChanged || rec.Class == box.ClassSecret
	}
	res.ProxyRestarted = secretChanged
	return s.converge(ctx, slug, secretChanged, envChanged)
}

// converge updates the environment files, then the secrets proxy (restarted on a secret change: it loads at start).
func (s *Values) converge(_ context.Context, _ string, secretChanged, _ bool) error {
	return s.b.ConvergeSecretsProxy(secretChanged)
}

func (s *Values) envValues(slug string) (map[string]string, error) {
	data, err := s.e.FS.ReadFile(box.RepoEnvFile(s.p, slug))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	return box.ParseEnvFile(data), nil
}

func (s *Values) writeEnv(slug string, env map[string]string) (bool, error) {
	file := box.RepoEnvFile(s.p, slug)
	old, readErr := s.e.FS.ReadFile(file)
	if len(env) == 0 {
		if err := s.e.FS.Remove(file); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	data := box.FormatEnvFile(env)
	if readErr == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := s.b.EnsureRootDir(box.RepoEnvDir(s.p), 0o755); err != nil {
		return false, err
	}
	return true, s.b.WriteRoot(file, data, 0o644)
}

func (s *Values) now() string {
	now := time.Now
	if s.e.Now != nil {
		now = s.e.Now
	}
	return now().UTC().Format(time.RFC3339)
}

func findValue(recs []box.RepoSecret, slug, name string) (box.RepoSecret, bool) {
	for _, r := range recs {
		if r.Repo == slug && r.Name == name {
			return r, true
		}
	}
	return box.RepoSecret{}, false
}

func SortedValues(recs []box.RepoSecret) []box.RepoSecret {
	out := append([]box.RepoSecret(nil), recs...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Repo != out[j].Repo {
			return out[i].Repo < out[j].Repo
		}
		return out[i].Name < out[j].Name
	})
	return out
}
