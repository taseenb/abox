package diag

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The contracts an installed extension provides: its socket unit active, its folder root:abox-NAME 0750, its socket
// 0660, one GET /health as root, and the group holding no account but abox's (each member reads the sockets). A URL
// provider: one GET URL/health.

func (d *Doctor) checkContracts(id string, m *ext.Manifest, options map[string]any) {
	name := "extension " + id
	for _, k := range slices.Sorted(maps.Keys(m.Provides)) {
		if m.Socketed(k) {
			d.checkProvided(name, m, k)
		} else {
			d.checkProvidedURL(name, m, k, options)
		}
	}
}

func (d *Doctor) checkProvidedURL(name string, m *ext.Manifest, k string, options map[string]any) {
	head := "provides " + k + ": "
	url, err := m.ProvideURL(k, options)
	if err != nil {
		d.fail(name, head+"its url: "+err.Error())
		return
	}
	if ok, why := sys.AskHealth(d.ctx, d.s.Web(), url, probeWait); !ok {
		d.fail(name, fmt.Sprintf("%s%s does not answer /health (%s). Run sudo systemctl status %s to see why", head, url, why, m.ProviderUnit(k)))
		return
	}
	d.ok(name, head+url+" answers /health")
}

func (d *Doctor) checkProvided(name string, m *ext.Manifest, k string) {
	head := "provides " + k + ": "
	socket := ext.SocketUnit(m.ID, k)
	switch st := sys.SystemctlWord(d.ctx, d.s.Runner, "is-active", socket); st {
	case "active":
	case "":
		d.fail(name, head+socket+" is not known to systemd. Run sudo abox config sync to write it")
		return
	default:
		d.fail(name, head+socket+" is "+st+". Run sudo systemctl status "+socket+" to see why")
		return
	}
	folder, sock := d.p.Root+ext.SvcFolder(k), d.p.Root+ext.SvcSocket(m.ID, k)
	// the folder and the socket are root's and the group's: an unprivileged doctor asks neither
	if !d.root {
		d.warn(name, head+socket+" listens. Run sudo abox doctor to check "+sock+" and its /health")
		return
	}
	group := ext.SvcGroup(k)
	gid, members, _ := sys.LookupGroup(d.ctx, d.s.Runner, group)
	again := "Run sudo systemctl restart " + socket + " to create it again"
	if !d.ownedBy(name, head, folder, fs.ModeDir, 0o750, group, gid, "Run sudo abox config sync to create it again") {
		return
	}
	if !d.ownedBy(name, head, sock, fs.ModeSocket, 0o660, group, gid, again) {
		return
	}
	// a harness's service at rest is not asked: its socket would start it
	answers := "answers /health"
	if unit := m.ProviderUnit(k); m.OnUseUnit(unit) && d.idle(unit) {
		answers = "listens; " + unit + " is " + apply.IdleWords
	} else if ok, failure := d.askHealth(sock); !ok {
		why := "no answer"
		if failure != nil {
			why = fmt.Sprintf("HTTP %d", failure.Status)
		}
		if failure != nil && failure.Kind == "auth" && d.credRefused == m.ID {
			d.ok(name, fmt.Sprintf("%s%s listens. Its /health returns the credential's refusal (see the %s credential row)", head, sock, m.ID))
			return
		}
		if failure != nil && failure.HostAway() && d.opt.AfterInstall {
			// the install's own check: the provider serves, and asks its host again by itself
			d.warn(name, fmt.Sprintf("%s%s listens, but its host is not available (%s: %s). Run sudo abox doctor to check it again", head, sock, why, failure.Text))
			return
		}
		if failure != nil && failure.HostAway() && d.awayFrom == m.ID {
			d.warn(name, fmt.Sprintf("%s%s listens, but its host is not available (%s). See the %s credential row", head, sock, why, m.ID))
			return
		}
		next := "Run sudo abox ext status " + m.ID
		if unit := m.ProviderUnit(k); unit != "" {
			next = "Run sudo systemctl status " + unit + " to see why"
		}
		d.fail(name, fmt.Sprintf("%s%s does not answer /health (%s). %s", head, sock, why, next))
		return
	}
	in := d.manifestInfo().in
	if others := sys.OtherMembers(members, d.p.User, in.Account.Name, in.AgentAccount.Name, in.WebAccount.Name); len(others) > 0 {
		fix := "Run sudo gpasswd -d " + others[0] + " " + group + " to remove it"
		if len(others) > 1 {
			fix = "Run sudo gpasswd -d NAME " + group + " for each one to remove them"
		}
		d.warn(name, fmt.Sprintf("%s%s %s, but the group %s holds %s, not an account of abox's. Each member can read the "+
			"providers' sockets. %s", head, sock, answers, group, strings.Join(others, ", "), fix))
		return
	}
	d.ok(name, fmt.Sprintf("%s%s is root's and %s's, mode 0660, and %s", head, sock, group, answers))
}

// ownedBy: path is root's and group's with mode; else a fail line.
func (d *Doctor) ownedBy(name, head, path string, kind fs.FileMode, mode fs.FileMode, group, gid, next string) bool {
	info, err := d.s.FS.Lstat(path)
	if err != nil {
		d.fail(name, head+path+" is missing. "+next)
		return false
	}
	owner, gr, known := sys.FileOwner(info)
	switch {
	case info.Mode().Type() != kind:
		d.fail(name, head+path+" is not a "+map[fs.FileMode]string{fs.ModeDir: "folder", fs.ModeSocket: "socket"}[kind]+". "+next)
		return false
	case gid == "":
		d.fail(name, head+"the group "+group+" is missing. Run sudo abox config sync to create it")
		return false
	case info.Mode().Perm() != mode || known && (owner != 0 || strconv.Itoa(gr) != gid):
		d.fail(name, fmt.Sprintf("%s%s belongs to uid %d and gid %d with mode %04o, not to root and %s with mode %04o. %s", head, path, owner, gr,
			info.Mode().Perm(), group, mode, next))
		return false
	}
	return true
}

// askHealth: GET /health on sock, and its error answer, nil for no answer (engine.AskSocketHealth's, not importable here).
func (d *Doctor) askHealth(sock string) (bool, *sys.RepoHostError) {
	dial := d.opt.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "unix", sock) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: probeWait, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(d.ctx, http.MethodGet, "http://abox/health", nil)
	if err != nil {
		return false, nil
	}
	res, err := client.Do(req)
	if err != nil {
		return false, nil
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 200 && res.StatusCode < 400 {
		return true, nil
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return false, sys.HealthFailure(res.StatusCode, body)
}
