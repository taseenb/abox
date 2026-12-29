package diag

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The doctor's repo host rows are the provider's, read on its socket as root and printed as given. With no repo host
// answering, one warning stands in for the rows.

type repoHost struct {
	h      *sys.RepoHost
	health sys.HostHealth
	repos  map[string]hostRepo
	// unreached: the enabled repositories out of the box's reach (no-access or no-push), by lower-case slug
	unreached map[string]bool
}

type hostRepo struct {
	st  sys.RepoState
	err error
}

func (d *Doctor) checkRepoHost() {
	h, err := sys.RepoHostOf(d.s.FS, d.p.Root)
	switch {
	case errors.Is(err, sys.ErrNoRepoHost):
		cat, _ := apply.Catalog(d.s.FS, d.p.Tree, d.p)
		if id := d.repoHostAdded(cat); id != "" {
			// added (installed, or configured and not applied yet), its socket not there: no ext add, which it has had
			d.warn("repo host", fmt.Sprintf("%s provides the repo host, but its socket is not there, so no work starts. Run sudo abox config sync to start it", id))
			return
		}
		d.warn("repo host", ext.NoProvider(ext.RepoHostContract, cat.ProvidersOf(ext.RepoHostContract), ", so no work starts"))
		return
	case err != nil:
		d.fail("repo host", err.Error())
		return
	}
	if d.opt.Dial != nil {
		h.Dial = d.opt.Dial
	}
	health, err := h.Health(d.ctx)
	if err != nil {
		d.hostFailed(h, err)
		return
	}
	d.host = &repoHost{h: h, health: health, repos: map[string]hostRepo{}}
	if auth := d.configuredAuth(h.Provider); auth != "" && health.Auth != "" && auth != health.Auth {
		d.warn(hostName(h)+" auth", fmt.Sprintf("the configuration sets %s (extensions.%s.auth), but %s serves %s. Run sudo abox config sync to restart it with the configured value",
			auth, h.Provider, hostName(h), health.Auth))
	}
	enabled, all := d.repoSlugs()
	rows, err := h.Checks(d.ctx, enabled, all)
	if err != nil {
		d.hostFailed(h, err)
		return
	}
	for _, c := range rows {
		d.check(c.Level, c.Name, c.Text)
	}
	// each enabled repository's repo, asked here once for the later rows too, and its access (the same question as the
	// host's own rows, so its answer is cached): the record says which it reaches and which it can push to
	var repos []box.ProbeRepo
	for _, slug := range enabled {
		r, _ := d.hostRepo(slug)
		var access *sys.RepoAccess
		if r.err == nil && r.st.Exists {
			if a, err := h.Access(d.ctx, slug, true); err == nil {
				access = &a
			} else if errors.Is(err, sys.ErrNoAccessRead) {
				// a host without the access read: repo's can_push, as repos add, the gateway and the push's preflight
				access = &sys.RepoAccess{Push: sys.AccessVerdict{OK: r.st.CanPush}}
			}
		}
		if repo, ok := apply.HostRepo(slug, r.st, r.err, access); ok {
			repos = append(repos, repo)
		}
	}
	record := apply.HostProbe(d.now(), health, rows, repos)
	d.host.unreached = apply.Unreached(record)
	d.recordHost(h, record)
}

// hostFailed: the provider's answer fails the credential's row; the plumbing's is one warning.
func (d *Doctor) hostFailed(h *sys.RepoHost, err error) {
	if !sys.RepoHostAnswered(err) {
		d.warn("repo host", fmt.Sprintf("%s did not answer on its socket (%v). Run sudo abox ext status %s", hostName(h), err, hostName(h)))
		return
	}
	var e *sys.RepoHostError
	refused := errors.As(err, &e) && e.Kind == "auth"
	if refused {
		d.credRefused = h.Provider
	}
	switch words := sys.RepoHostWords(err); {
	case refused && d.opt.AfterInstall && !d.credentialSet(h.Provider):
		// the install's own check: a code host's credential is often set after the install (the provider's page in the web UI)
		d.warn(hostName(h)+" credential", "not set yet: "+words)
	case e.HostAway():
		d.hostAway, d.awayFrom = true, h.Provider
		if d.opt.AfterInstall {
			// the install's own check: the code host does not answer now, which is no fault of the install's
			d.warn(hostName(h)+" credential", "not tested: "+words)
		} else {
			d.fail(hostName(h)+" credential", words)
		}
	default:
		d.fail(hostName(h)+" credential", words)
	}
	if !e.HostAway() { // a host that is away says nothing of the credential: its last probe stays
		d.recordHost(h, apply.HostProbeFailed(d.now(), err))
	}
}

// agentdFailed: agentd's error; a code host that does not answer is a warning here, as its credential's row says it.
func (d *Doctor) agentdFailed(doc *box.StatusDoc) {
	if d.hostAway && doc.HostAway {
		d.warn("agentd", "waiting for the code host: "+doc.Error)
		return
	}
	d.fail("agentd", "last cycle failed: "+or(doc.Error, "unknown"))
}

func (d *Doctor) credentialSet(provider string) bool {
	cat, _ := apply.CatalogWithOutside(d.s.FS, d.p.Tree, d.p)
	m := cat[provider]
	if m == nil {
		return false
	}
	for name, c := range m.Credentials {
		if c.Supplied && d.ab.Store.Has(name) {
			return true
		}
	}
	return false
}

// recordHost keeps the repo host's answer as its last probe (as root: probes.json is root's).
func (d *Doctor) recordHost(h *sys.RepoHost, r box.ProbeRecord) {
	if !d.root || h.Provider == "" {
		return
	}
	d.newBox(io.Discard).SetProbe(h.Provider, r)
}

func (d *Doctor) configuredAuth(provider string) string {
	st := d.deployedInfo()
	if provider == "" || !st.exists || !st.ok {
		return ""
	}
	return st.cfg.ExtensionOption(provider, "auth")
}

func (d *Doctor) hostRepo(slug string) (hostRepo, bool) {
	if d.host == nil {
		return hostRepo{}, false
	}
	if r, ok := d.host.repos[slug]; ok {
		return r, true
	}
	st, err := d.host.h.Repo(d.ctx, slug)
	r := hostRepo{st: st, err: err}
	d.host.repos[slug] = r
	return r, true
}

func (d *Doctor) repoSlugs() (enabled, all []string) {
	st := d.deployedInfo()
	if st.exists && st.ok {
		c := st.cfg
		return c.EnabledRepoSlugs(), c.RepoSlugs()
	}
	return nil, nil
}

func (d *Doctor) now() time.Time {
	if d.s.Now != nil {
		return d.s.Now()
	}
	return time.Now()
}

func hostName(h *sys.RepoHost) string {
	if h.Provider != "" {
		return h.Provider
	}
	return "the repo host"
}

// repoHostAdded: the catalog's repo host the box has added (installed, as status's needs read it, or configured: config
// sync applies it), "" with none.
func (d *Doctor) repoHostAdded(cat ext.Catalog) string {
	m := d.manifestInfo()
	state, _ := ext.StateOf(&m.in)
	cfg := d.providerConfig()
	for _, id := range cat.ProvidersOf(ext.RepoHostContract) {
		if inst, ok := state[id]; (ok && inst.Status != ext.StatusFailed) || cfg.Extension(id) != nil {
			return id
		}
	}
	return ""
}
