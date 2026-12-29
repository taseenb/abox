package diag

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// checkSecretsProxy says nothing on a box with no secret, unless a proxy unit is left over.
func (d *Doctor) checkSecretsProxy() {
	unit := filepath.Join(d.p.Systemd, box.SecretsProxyUnit)
	var secrets []box.RepoSecret
	for _, r := range d.manifestInfo().in.RepoSecrets {
		if r.Class == box.ClassSecret {
			secrets = append(secrets, r)
		}
	}
	if len(secrets) == 0 {
		if isRegular(d.s.FS, unit) {
			d.warn("secrets proxy", box.SecretsProxyUnit+" is installed but no repository secret is set. Run sudo abox config sync to remove it")
		}
		return
	}
	if !isRegular(d.s.FS, unit) {
		d.fail("secrets proxy", box.SecretsProxyUnit+" is missing although a repository secret is set. Run sudo abox config sync")
		return
	}
	if sys.Systemctl(d.ctx, d.s.Runner, "is-enabled", "--quiet", box.SecretsProxyUnit) != nil || sys.Systemctl(d.ctx, d.s.Runner, "is-active", "--quiet", box.SecretsProxyUnit) != nil {
		d.fail("secrets proxy", box.SecretsProxyUnit+" is not enabled and active. Run sudo abox config sync to restart it, "+
			"and sudo journalctl -u abox-secrets-proxy to see why it stopped")
		return
	}
	const again = ". Run sudo abox config sync to make it again"
	if problem := d.socketProblem(box.SecretsProxySocketUnit, "secrets proxy", again); problem != "" {
		d.fail("secrets proxy", problem)
		return
	}
	// a test root with no TCP table (the replays): nothing listens there, as with the gateway's
	if !d.test() || isRegular(d.s.FS, filepath.Join(d.p.Root, "proc", "net", "tcp")) {
		if problem := d.portOwner(box.SecretsProxySocketUnit, box.SecretsProxyAddr()); problem != "" {
			d.fail("secrets proxy", problem)
			return
		}
	}
	var unsealed []string
	for _, r := range secrets {
		if !d.ab.Store.Has(r.Credential) {
			unsealed = append(unsealed, r.Repo+" "+r.Name)
		}
	}
	if !d.ab.Store.Has(box.SecretsCAKey) {
		unsealed = append(unsealed, "the box CA's key")
	}
	if len(unsealed) > 0 {
		d.fail("secrets proxy", "not sealed: "+strings.Join(unsealed, ", ")+". Set them again with abox secret set")
		return
	}
	hosts := box.BoundHosts(secrets)
	cert, _ := d.s.FS.ReadFile(box.ProxyCAFile(d.p))
	if !box.ProxyCACurrent(cert, hosts, d.s.Now()) {
		d.warn("secrets proxy", "the box CA is missing, ends within 30 days, or does not cover the bound hosts. Run sudo abox config sync to issue it again")
		return
	}
	system, _ := d.s.FS.ReadFile(filepath.Join(d.p.Root, box.SystemCABundle))
	if bundle, _ := d.s.FS.ReadFile(box.ProxyBundleFile(d.p)); !bytes.Equal(bundle, box.ProxyBundle(system, cert)) {
		d.warn("secrets proxy", "its CA bundle is not the system's certificates and the box CA as they are now (ca-certificates "+
			"changed since). Run sudo abox config sync to rebuild it")
		return
	}
	d.ok("secrets proxy", fmt.Sprintf("%d secret(s) for %d host(s), and the box CA is current", len(secrets), len(hosts)))
}

// checkSecretValues warns of a binding over a public suffix or to a host of the local network, a secret bound to the repo host's domain, and a plain value
// shaped like a credential. A sealed value is never read.
func (d *Doctor) checkSecretValues() {
	recs := d.manifestInfo().in.RepoSecrets
	if len(recs) == 0 {
		return
	}
	var wide, local, risky []string
	plain := map[string][]string{}
	for _, r := range recs {
		switch r.Class {
		case box.ClassSecret:
			onHost := ""
			for _, h := range r.Hosts {
				if box.WildcardOverPublicSuffix(h) {
					wide = append(wide, r.Repo+" "+r.Name+" ("+h+")")
				}
				if box.LocalHost(strings.TrimPrefix(h, "*.")) {
					local = append(local, r.Repo+" "+r.Name+" ("+h+")")
				}
				if onHost == "" && box.WithinHost(h, d.hostDomain(r.Repo)) {
					onHost = h
				}
			}
			if onHost != "" {
				risky = append(risky, r.Repo+" "+r.Name+" (bound to "+onHost+", the repo host's)")
			}
		case box.ClassPlain:
			plain[r.Repo] = append(plain[r.Repo], r.Name)
		}
	}
	for repo, names := range plain {
		env, _ := d.s.FS.ReadFile(box.RepoEnvFile(d.p, repo))
		for _, line := range strings.Split(string(env), "\n") {
			name, value, ok := strings.Cut(line, "=")
			if ok && slices.Contains(names, name) && box.CredentialShaped(value) {
				risky = append(risky, repo+" "+name+" (a plain value shaped like a credential)")
			}
		}
	}
	sort.Strings(risky)
	if len(wide) > 0 {
		d.warn("secret bindings", "bound to every site under a public suffix: "+strings.Join(wide, ", ")+
			". Run sudo abox secret set ... --host with the exact host names to set them again")
	}
	if len(local) > 0 {
		d.warn("secret bindings", "bound to a host of the local network, which the secrets proxy does not reach: "+strings.Join(local, ", ")+
			". Run sudo abox secret set ... --host with a host of the internet, or sudo abox secret rm")
	}
	if len(risky) > 0 {
		d.warn("credential values", "the agents could act with "+strings.Join(risky, ", ")+
			", which abox otherwise never lets them. A package registry needs only a token that can read packages")
	}
}

// hostDomain: the host of the repo host's remote URL, asked once a run.
func (d *Doctor) hostDomain(slug string) string {
	if d.remoteRead {
		return d.remote
	}
	d.remoteRead = true
	h, err := sys.RepoHostOf(d.s.FS, d.p.Root)
	if err != nil {
		return ""
	}
	if d.opt.Dial != nil {
		h.Dial = d.opt.Dial
	}
	d.remote, _ = h.Remote(d.ctx, slug)
	return d.remote
}
