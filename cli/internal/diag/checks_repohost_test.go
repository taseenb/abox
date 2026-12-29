package diag

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
)

func only(checks []Check, names ...string) []Check {
	var out []Check
	for _, c := range checks {
		for _, n := range names {
			if c.Name == n {
				out = append(out, c)
			}
		}
	}
	return out
}

// githubNames: the doctor's GitHub rows, the repo host's and the chassis's own.
var githubNames = []string{"repo host", "github auth", "github credential", "github token expiry", "same account", "token reach",
	"github app permissions", "github app events", "github app install", "installation reach", "github auth"}

// appRows: the App's checks when all is well, as the github extension says them.
func appRows() []contracttest.FakeCheck {
	return []contracttest.FakeCheck{
		{Name: "github credential", Level: "ok", Text: "sealed; App key accepted (app abox-test, acting as abox-test[bot])"},
		{Name: "github app permissions", Level: "ok", Text: "what abox needs, nothing more"},
		{Name: "github app install", Level: "ok", Text: "on every enabled repository (1)"},
		{Name: "installation reach", Level: "ok", Text: "only the configured repositories"},
	}
}

func appWorld(t *testing.T) *doctorWorld {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", strings.Replace(reposConfig(`[{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false}]`), `"extensions": {`, `"extensions": {"github": {"auth": "app"}, `, 1), 0o644)
	w.write("etc/credstore.encrypted/abox-github-app-key.cred", "sealed\n", 0o600)
	w.write("etc/systemd/system/abox-agentd.service", "[Service]\nSupplementaryGroups=abox-trigger-1 abox-repo-host-1\n", 0o644)
	w.host = &contracttest.RepoHostFake{Health: contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}, Checks: appRows(),
		Repos: []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true, Private: true}}}
	return w
}

// The rows are the provider's, as given; it is asked once and the chassis runs no probe of its own.
func TestTheGitHubRowsAreTheRepoHosts(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", reposConfig(`[{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false}]`), 0o644)
	w.host.Checks = []contracttest.FakeCheck{
		{Name: "github credential", Level: "ok", Text: "sealed; token accepted (login abox-test-bot)"},
		{Name: "github token expiry", Level: "warn", Text: "expires in 3 day(s) (2026-11-16 12:00:00 UTC); rotate it before then"},
		{Name: "same account", Level: "warn", Text: "the token's account owns o/r: its own comments are ignored"},
		{Name: "token reach", Level: "warn", Text: "the token can push to 2 repositories abox does not manage: a/b, c/d"},
	}
	got := w.checkup((*Doctor).checkCredentials)
	wantChecks(t, only(got.Checks, githubNames...),
		ok("github credential", "sealed; token accepted (login abox-test-bot)"),
		warn("github token expiry", "expires in 3 day(s) (2026-11-16 12:00:00 UTC); rotate it before then"),
		warn("same account", "the token's account owns o/r: its own comments are ignored"),
		warn("token reach", "the token can push to 2 repositories abox does not manage: a/b, c/d"))
	if asked := w.asked("/checks"); len(asked) != 1 || asked[0] != "/checks?managed=o%2Fr&managed=o%2Ft&repos=o%2Fr" {
		t.Errorf("checks asked: %q", asked)
	}
	for _, c := range w.run.Calls() {
		if strings.Contains(c, "systemd-run") || strings.Contains(c, "github_token") {
			t.Errorf("the chassis probed GitHub itself: %s", c)
		}
	}

	// a fail row is the report's failure, and an App's rows are printed as given just the same
	w = appWorld(t)
	w.host.Checks = append(appRows()[:1], contracttest.FakeCheck{Name: "github app permissions", Level: "fail",
		Text: "the App lacks issues (its settings on GitHub > Permissions)"})
	got = w.checkup((*Doctor).checkCredentials)
	wantChecks(t, only(got.Checks, githubNames...),
		ok("github credential", "sealed; App key accepted (app abox-test, acting as abox-test[bot])"),
		fail("github app permissions", "the App lacks issues (its settings on GitHub > Permissions)"))
	if !got.Failed() {
		t.Error("a fail row did not fail the report")
	}
}

func TestTheRepoHostsFailures(t *testing.T) {
	// the provider's answer: its hint is the credential's failure, and nothing more is asked
	w := newDoctorWorld(t)
	w.host.Errors = map[string]contracttest.FakeError{"/health": {Kind: "auth", Error: "gh api user failed: HTTP 401",
		Hint: "GitHub rejected the token: sudo abox auth set github_token"}}
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, githubNames...),
		fail("github credential", "GitHub rejected the token: sudo abox auth set github_token"))
	if asked := w.asked("/checks"); len(asked) != 0 {
		t.Errorf("checks were asked after health failed: %q", asked)
	}
	w = newDoctorWorld(t)
	w.host.Errors = map[string]contracttest.FakeError{"/checks": {Kind: "transient", Error: "the github extension's checks did not finish within 100 seconds"}}
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, githubNames...),
		fail("github credential", "the github extension's checks did not finish within 100 seconds"))

	// the plumbing's (nothing listens on the socket, an answer with no kind): one warning, the provider's lines say why
	w = newDoctorWorld(t)
	w.bindHost(false)
	dir := contracttest.ShortDir(t)
	ln, err := net.Listen("unix", filepath.Join(dir, "github.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	if err := os.Symlink(dir, filepath.Join(w.root, filepath.FromSlash(hostFolder))); err != nil {
		t.Fatal(err)
	}
	got := only(w.checkup((*Doctor).checkCredentials).Checks, githubNames...)
	if len(got) != 1 || got[0].Status != StatusWarn || got[0].Name != "repo host" ||
		!strings.HasPrefix(got[0].Detail, "github did not answer on its socket (repo-host@1 health: no answer on "+filepath.Join(dir, "github.sock")) ||
		!strings.HasSuffix(got[0].Detail, "). Run sudo abox ext status github") {
		t.Errorf("no answer: %s", showChecks(got))
	}
	w = newDoctorWorld(t)
	w.host.Errors = map[string]contracttest.FakeError{"/health": {Status: 503, Error: "repo-host@1: github is not answering"}}
	if got := only(w.checkup((*Doctor).checkCredentials).Checks, githubNames...); len(got) != 1 || got[0].Name != "repo host" || got[0].Status != StatusWarn {
		t.Errorf("the bridge's answer: %s", showChecks(got))
	}
}

// With no repo host bound the GitHub rows say so once, a warning, not a failure per row.
func TestNoRepoHostIsOneWarning(t *testing.T) {
	for _, unbind := range []func(w *doctorWorld){
		func(w *doctorWorld) { w.bindHost(false) },
		func(w *doctorWorld) { w.remove("run/abox-svc/repo-host-1") },
	} {
		w := newDoctorWorld(t)
		w.write("etc/abox/config.json", reposConfig(`[{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`), 0o644)
		unbind(w)
		got := w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkRepos(); d.checkVisibility() })
		wantChecks(t, only(got.Checks, githubNames...),
			warn("repo host", "This box has no repo host, so no work starts. Run sudo abox ext add github to add one"))
		wantChecks(t, only(got.Checks, "repo o/r"), ok("repo o/r", "cloned at its first run"))
		if got.Failed() || len(w.host.Seen()) != 0 {
			t.Errorf("unbound: failed %v, asked %q", got.Failed(), w.host.Seen())
		}
	}
}

// A repo host the box has added (configured, or installed) whose socket is not there is not "no repo host": the row
// names it and config sync, never ext add of what is already added.
func TestAnAddedRepoHostWithNoSocketNamesIt(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"extensions": {"github": {"auth": "token"}, `, 1), 0o644)
	w.remove("run/abox-svc/repo-host-1")
	got := w.checkup((*Doctor).checkCredentials)
	wantChecks(t, only(got.Checks, "repo host"),
		warn("repo host", "github provides the repo host, but its socket is not there, so no work starts. Run sudo abox config sync to start it"))
}

// The auth is the repo host's, shown as given; a configuration that gives another warns, under the provider's name.
func TestTheAuthIsTheRepoHosts(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"extensions": {"github": {"auth": "token"}, `, 1), 0o644)
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	w.host.Checks = appRows()
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, "github auth"),
		warn("github auth", "the configuration sets token (extensions.github.auth), but github serves app. Run sudo abox config sync to restart it with the configured value"))

	w = appWorld(t)
	if got := only(w.checkup((*Doctor).checkCredentials).Checks, "github auth"); len(got) != 0 {
		t.Errorf("the auths agree: %s", showChecks(got))
	}
	// a configuration that gives none: nothing to compare
	w = newDoctorWorld(t)
	w.host.Health = contracttest.FakeHealth{Auth: "app", Login: "abox-test[bot]"}
	if got := only(w.checkup((*Doctor).checkCredentials).Checks, "github auth", "gh app credential"); len(got) != 0 {
		t.Errorf("no auth configured: %s", showChecks(got))
	}
}

// Another provider's rows are named by its id, its auth as given; its record is kept under its id.
func TestAnotherRepoHostIsNamedByItsID(t *testing.T) {
	w := newDoctorWorld(t)
	w.hostID = "forge"
	w.bindHost(true)
	w.write("etc/abox/config.json", strings.Replace(doctorConfig, `"extensions": {`, `"extensions": {"forge": {"auth": "token"}, `, 1), 0o644)
	w.host.Health = contracttest.FakeHealth{Auth: "oauth", Login: "forge-bot"}
	w.host.Checks = []contracttest.FakeCheck{{Name: "forge credential", Level: "ok", Text: "accepted"}}
	w.newDoctorAs(true)
	got := w.checkup((*Doctor).checkCredentials).Checks
	wantChecks(t, only(got, "forge auth", "forge credential", "github auth", "github credential"),
		warn("forge auth", "the configuration sets token (extensions.forge.auth), but forge serves oauth. Run sudo abox config sync to restart it with the configured value"),
		ok("forge credential", "accepted"))
	if r, found := apply.ReadProbes(sys.OSFS{}, w.p).Probes["forge"]; !found || r.Login != "forge-bot" {
		t.Errorf("the record under the provider's id: %+v (found %v)", r, found)
	}

	w = newDoctorWorld(t)
	w.hostID = "forge"
	w.bindHost(true)
	w.host.Errors = map[string]contracttest.FakeError{"/health": {Kind: "auth", Error: "401", Hint: "the forge refused its key"}}
	wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, "forge credential"), fail("forge credential", "the forge refused its key"))
}

// No row asks for the token broker: an App box has none, and the units check wants none.
func TestTheDoctorAsksForNoBroker(t *testing.T) {
	w := appWorld(t)
	got := w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkUnits() }).Checks
	if g := only(got, "github auth"); len(g) != 0 {
		t.Errorf("an App box without a broker: %+v", g)
	}
	if g := only(got, "unit files"); len(g) != 1 || strings.Contains(g[0].Detail, "abox-github-app") {
		t.Errorf("the units check: %+v", g)
	}
}

func (w *doctorWorld) remove(rel string) {
	w.t.Helper()
	if err := os.Remove(filepath.Join(w.root, rel)); err != nil {
		w.t.Fatal(err)
	}
}

// As root, the doctor keeps the repo host's answer as the credential's last probe (the web shows it).
func TestARootDoctorRecordsTheRepoHostsProbe(t *testing.T) {
	w := newDoctorWorld(t)
	w.newDoctorAs(true)
	w.checkup((*Doctor).checkCredentials)
	r, found := apply.ReadProbes(sys.OSFS{}, w.p).Probes["github"]
	if !found || r.OK == nil || !*r.OK || r.Verdict != box.ProbeOK || r.Login != contracttest.FakeLogin || r.At != "2026-11-13T12:00:00Z" {
		t.Errorf("the record: %+v (found %v)", r, found)
	}

	// each enabled repository's repo answer is the record's state of it (the web's "Reaches all N repositories")
	w = appWorld(t)
	w.write("etc/abox/config.json", strings.Replace(reposConfig(`[{"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/s","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/t","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":false}]`), `"extensions": {`, `"extensions": {"github": {"auth": "app"}, `, 1), 0o644)
	w.host.SlugErrors = map[string]contracttest.FakeError{"o/s": {Kind: "refused", Error: "the GitHub App is not installed on o/s"}}
	w.newDoctorAs(true)
	w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkVisibility() })
	r = apply.ReadProbes(sys.OSFS{}, w.p).Probes["github"]
	if want := []box.ProbeRepo{{Slug: "o/r", State: box.ProbeOK}, {Slug: "o/s", State: "no-access"}}; !reflect.DeepEqual(r.Repos, want) {
		t.Errorf("the record's repositories: %+v, want %+v", r.Repos, want)
	}
	if asked := w.asked("/repo"); len(asked) != 2 {
		t.Errorf("repo asked once for each enabled repository: %q", asked)
	}

	// a host that is away changes no record; a refused credential does
	for kind, want := range map[string]string{"transient": box.ProbeOK, "rate": box.ProbeOK, "auth": box.ProbeFailed} {
		w = newDoctorWorld(t)
		w.newDoctorAs(true)
		w.checkup((*Doctor).checkCredentials)
		w.host.Errors = map[string]contracttest.FakeError{"/checks": {Kind: kind, Error: "it failed"}}
		w.newDoctorAs(true)
		w.checkup((*Doctor).checkCredentials)
		if r := apply.ReadProbes(sys.OSFS{}, w.p).Probes["github"]; r.Verdict != want {
			t.Errorf("%s: the record: %+v, want %s", kind, r, want)
		}
	}

	w = newDoctorWorld(t)
	w.checkup((*Doctor).checkCredentials)
	if _, err := os.Stat(apply.ProbesPath(w.p)); !os.IsNotExist(err) {
		t.Errorf("an unprivileged doctor wrote probes.json: %v", err)
	}
}

// The probe's states from access: a repository the host sees but the box cannot push to is no-push, one it
// refuses no-access; the projects line names each member out of reach, from this run's probe (the access rows say
// why), else from the record (its hint the doctor that says why).
func TestAProjectNamesAMemberOutOfReach(t *testing.T) {
	w := newDoctorWorld(t)
	w.write("etc/abox/config.json", projectsConfig(t, `[
      {"slug":"o/r","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/ro","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true},
      {"slug":"o/s","base":"main","setup":[],"test":[],"timeout_min":30,"enabled":true}]`,
		`[{"name":"shop","repos":["o/r","o/ro","o/s"]}]`), 0o644)
	w.host.Repos = []contracttest.FakeRepo{{Slug: "o/r", DefaultBranch: "main", CanPush: true}, {Slug: "o/ro", DefaultBranch: "main"}}
	w.host.SlugErrors = map[string]contracttest.FakeError{"o/s": {Kind: "refused", Error: "the token cannot see o/s"}}
	w.newDoctorAs(true)
	got := w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkProjects() }).Checks
	r := apply.ReadProbes(sys.OSFS{}, w.p).Probes["github"]
	want := []box.ProbeRepo{{Slug: "o/r", State: box.ProbeOK}, {Slug: "o/ro", State: "no-push"}, {Slug: "o/s", State: "no-access"}}
	if !reflect.DeepEqual(r.Repos, want) {
		t.Errorf("the record's repositories: %+v, want %+v", r.Repos, want)
	}
	if asked := w.asked("/repo/access"); len(asked) != 2 {
		t.Errorf("access asked for each repository the host sees: %q", asked)
	}
	// a host without the access read (404): repo's can_push says the same
	w.host.NoAccess = true
	w.newDoctorAs(true)
	w.checkup((*Doctor).checkCredentials)
	if r := apply.ReadProbes(sys.OSFS{}, w.p).Probes["github"]; !reflect.DeepEqual(r.Repos, want) {
		t.Errorf("without the access read, the record's repositories: %+v, want %+v", r.Repos, want)
	}
	w.host.NoAccess = false
	w.newDoctorAs(true)
	got = w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkProjects() }).Checks
	wantChecks(t, only(got, "project shop"),
		fail("project shop", "the box's "+manifestTitle+" access does not reach o/ro"),
		fail("project shop", "the box's "+manifestTitle+" access does not reach o/s"))
	// a doctor that did not ask the host this run reads the record
	w.newDoctorAs(false)
	wantChecks(t, only(w.checkup((*Doctor).checkProjects).Checks, "project shop"),
		fail("project shop", "the box's "+manifestTitle+" access does not reach o/ro. Run sudo abox doctor to see why"),
		fail("project shop", "the box's "+manifestTitle+" access does not reach o/s. Run sudo abox doctor to see why"))
}

// manifestTitle: the github extension's name in the doctor world's catalog.
const manifestTitle = "GitHub"

// A code host that does not answer is one failure of a plain doctor, on its credential's row, and a warning after an
// install; agentd, which waits for it, is a warning in both. agentd's own failure still fails.
func TestACodeHostThatDoesNotAnswerIsOneFailure(t *testing.T) {
	const words, late = "no answer from GitHub. Check the box's network", "no answer from GitHub in 3 s. Check the box's network"
	for _, c := range []struct {
		name         string
		afterInstall bool
		status       string // agentd's own words for the same wait, or another failure
		want         []Check
	}{
		{"a plain doctor", false, late, []Check{fail("github credential", words), warn("agentd", "waiting for the code host: "+late)}},
		{"a plain doctor, another failure", false, "it broke", []Check{fail("github credential", words), fail("agentd", "last cycle failed: it broke")}},
		{"the install's check", true, late, []Check{warn("github credential", "not tested: "+words), warn("agentd", "waiting for the code host: "+late)}},
		{"the install's check, another failure", true, "it broke", []Check{warn("github credential", "not tested: "+words), fail("agentd", "last cycle failed: it broke")}},
	} {
		for _, failed := range []struct{ route, kind string }{{"/health", "transient"}, {"/health", "rate"}, {"/checks", "transient"}, {"/checks", "rate"}} {
			t.Run(c.name+" "+failed.route+" "+failed.kind, func(t *testing.T) {
				w := appWorld(t)
				w.d.opt.AfterInstall = c.afterInstall
				w.host.Errors = map[string]contracttest.FakeError{failed.route: {Kind: failed.kind, Error: "no answer from GitHub", Hint: words}}
				w.write("home/abox/.local/state/abox/status.json", fmt.Sprintf(`{"state":"error","error":%q,"host_away":%t}`, c.status, c.status == late), 0o600)
				got := w.checkup(func(d *Doctor) { d.checkCredentials(); d.checkAgentd() }).Checks
				wantChecks(t, only(got, append([]string{"agentd"}, githubNames...)...), c.want...)
			})
		}
	}
}

// A code host's credential not sealed yet fails a plain doctor but warns after an install; sealed and refused fails.
func TestACredentialNotSetYetIsTheInstallsWarning(t *testing.T) {
	const hint = "the github extension holds no GitHub App key: abox ext op github set_app (or the GitHub page in Settings)"
	for _, c := range []struct {
		name         string
		afterInstall bool
		sealed       bool
		status       string
		detail       string
	}{
		{"a plain doctor", false, false, StatusFail, hint},
		{"the install's check", true, false, StatusWarn, "not set yet: " + hint},
		{"the install's check, a key sealed", true, true, StatusFail, hint},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := appWorld(t)
			if !c.sealed {
				for _, cred := range []string{"github_app_key", "github_token"} {
					_ = os.Remove(filepath.Join(w.root, "etc", "credstore.encrypted", box.CredentialFile(cred)))
				}
			}
			w.d.opt.AfterInstall = c.afterInstall
			w.host.Errors = map[string]contracttest.FakeError{"/health": {Kind: "auth", Error: "no github_app_key credential is sealed for the github extension", Hint: hint}}
			wantChecks(t, only(w.checkup((*Doctor).checkCredentials).Checks, githubNames...), Check{c.status, "github credential", c.detail, ""})
		})
	}
}
