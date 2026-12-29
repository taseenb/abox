package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/gateway"
	"github.com/taseenb/abox/cli/internal/sys"
)

// folderState is what a push must not change when it is refused: each folder's status, branches and HEAD, and the
// origins' branches.
func (w *sessionWorld) folderState(t *testing.T, dirs ...string) string {
	t.Helper()
	var out []string
	for _, dir := range dirs {
		out = append(out, w.in(t, dir, "status", "--porcelain"), w.in(t, dir, "branch", "-a", "-v", "--no-abbrev"))
	}
	for _, slug := range []string{"acme/web", "other/web"} {
		out = append(out, w.in(t, filepath.Join(w.origins, slug+".git"), "branch", "-v", "--no-abbrev"))
	}
	return strings.Join(out, "\n")
}

// One member that cannot be pushed refuses the whole push, each refused member named, and nothing changes in any
// folder (the commit, the move to abox/, the default branch's reset all wait for the preflight).
func TestSessionPushIsAllOrNothing(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	web, other := filepath.Join(w.work, "project.shop/acme__web"), filepath.Join(w.work, "project.shop/other__web")
	writeFile(t, filepath.Join(web, "a.txt"), "a\n")
	w.in(t, other, "switch", "-q", "-c", "topic")
	writeFile(t, filepath.Join(other, "b.txt"), "b\n")
	w.in(t, other, "add", "-A")
	w.in(t, other, "commit", "-q", "-m", "topic work")
	before := w.folderState(t, web, other)
	w.denied = map[string]string{"other/web": "The box's credential cannot push to other/web. The token is read-only."}
	_, err := sessionPush(context.Background(), w.d, SessionPushArgs{Unit: "shop", Title: "Both", PR: true})
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindRefused ||
		e.Detail != "nothing was pushed.\nother/web: The box's credential cannot push to other/web. The token is read-only." {
		t.Fatalf("a member that cannot be pushed: %v", err)
	}
	if after := w.folderState(t, web, other); after != before {
		t.Fatalf("a refused push changed the folders:\n%s\n---\n%s", before, after)
	}
	// the prepare's first clones asked too, without change
	if strings.Join(w.asked, ";") != "acme/web false;other/web false;acme/web true;other/web true" || len(w.drafts) != 0 {
		t.Fatalf("asked %v, drafts %v", w.asked, w.drafts)
	}
}

// --pr on a pushed branch with nothing new opens its draft, then names the one already open; a member's row counts
// the files it committed; the drafts' body names every member of the change.
func TestSessionPushDraftsAPushedBranchAndNamesTheChange(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "shop")
	web, other := filepath.Join(w.work, "project.shop/acme__web"), filepath.Join(w.work, "project.shop/other__web")
	writeFile(t, filepath.Join(web, "a.txt"), "a\n")
	writeFile(t, filepath.Join(web, "b.txt"), "b\n")
	writeFile(t, filepath.Join(other, "c.txt"), "c\n")
	res := w.push(t, SessionPushArgs{Unit: "shop", Title: "One change"})
	if m := res.Members[0]; m.Result != PushedResult || m.Committed != 2 || m.Branch != "abox/one-change" || res.Members[1].Committed != 1 {
		t.Fatalf("the first push: %+v", res.Members)
	}
	asked := len(w.asked)
	res = w.push(t, SessionPushArgs{Unit: "shop", PR: true})
	// a member with nothing to push whose draft opens is asked too, with change (the preflight's draftable members)
	if got := strings.Join(w.asked[asked:], ";"); got != "acme/web true;other/web true" {
		t.Fatalf("--pr with nothing new asked %q", got)
	}
	for _, m := range res.Members {
		if m.Result != NothingToPush || m.Draft != DraftOpened || m.Link != "https://host.test/"+m.Repo+"/pull/1" {
			t.Fatalf("--pr with nothing new: %+v", m)
		}
	}
	if want := "Pushed from an abox session. Part of one change across acme/web, other/web (branch abox/one-change)."; w.bodies[0] != want {
		t.Fatalf("the body: %q", w.bodies[0])
	}
	if res = w.push(t, SessionPushArgs{Unit: "shop", PR: true}); res.Members[0].Draft != AlreadyOpen {
		t.Fatalf("--pr twice: %+v", res.Members[0])
	}
	if strings.Join(w.drafts, ";") != "acme/web abox/one-change One change;other/web abox/one-change One change;"+
		"acme/web abox/one-change One change;other/web abox/one-change One change" {
		t.Fatalf("drafts: %v", w.drafts)
	}
}

// A branch that moved on the host: the fix as its own sentence, with the host's name.
func TestSessionPushNamesAMovedBranch(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "acme/api")
	web := filepath.Join(w.work, "acme__api")
	w.in(t, web, "switch", "-q", "-c", "feat")
	writeFile(t, filepath.Join(web, "a.txt"), "a\n")
	w.push(t, SessionPushArgs{Unit: "acme/api", Title: "first"})
	w.in(t, web, "reset", "-q", "--hard", "HEAD~1")
	writeFile(t, filepath.Join(web, "b.txt"), "b\n")
	res := w.push(t, SessionPushArgs{Unit: "acme/api", Title: "second"})
	m := res.Members[0]
	if m.Result != RefusedResult || m.Lines[len(m.Lines)-1] != "The branch moved on Forge. Run git pull --rebase in the folder, then abox push again." {
		t.Fatalf("a moved branch: %+v", m)
	}
}

func TestTheAccessReasons(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	no := sys.RepoAccess{Push: sys.AccessVerdict{Why: "Install the App on acme: https://host.test/apps/abox/installations/new."}}
	change := sys.RepoAccess{Push: sys.AccessVerdict{OK: true}, Change: &sys.AccessVerdict{Why: "The token cannot write pull requests."}}
	for _, c := range []struct {
		a    sys.RepoAccess
		err  error
		pr   bool
		want string
	}{
		{a: sys.RepoAccess{Push: sys.AccessVerdict{OK: true}}, want: ""},
		{a: no, want: "The box's credential cannot push to acme/web. Install the App on acme: https://host.test/apps/abox/installations/new."},
		{a: sys.RepoAccess{Push: sys.AccessVerdict{Why: "The box's credential cannot push to acme/web."}}, want: "The box's credential cannot push to acme/web."},
		{a: change, pr: false, want: ""},
		{a: change, pr: true, want: "The box's credential cannot open changes on acme/web. The token cannot write pull requests."},
		{err: &sys.RepoHostError{Kind: "auth", Text: "bad credentials"}, want: "Forge refused the box's credential. Run sudo abox doctor to see why."},
		{err: &sys.RepoHostError{Kind: "rate", Text: "slow down", RetryAfter: 30 * time.Minute},
			want: "Forge's rate limit for the box's credential ends at 14:30. Run abox push again then."},
		{err: &sys.RepoHostError{Kind: "transient", Text: "upstream timeout"},
			want: "Forge could not tell whether the box can push to acme/web (upstream timeout). Run abox push again in a minute."},
		{err: box.ErrGatewayNoRepo,
			want: "acme/web is not one of the box's repositories. From your computer, run abox repos add acme/web."},
		{err: fmt.Errorf("%w. From your computer, run abox doctor to see why.", box.ErrGatewayNoAnswer),
			want: "The gateway does not answer. From your computer, run abox doctor to see why."},
	} {
		if got := accessReason("Forge", "acme/web", c.a, c.err, c.pr, doctorAsRoot, now); got != c.want {
			t.Errorf("%+v %v: %q, want %q", c.a, c.err, got, c.want)
		}
	}
}

// Abox push run by the person's account itself: git as the caller, the unit from the working directory, the
// access and the draft asked of the gateway in process.
func TestAPersonPushesFromTheirFolder(t *testing.T) {
	w := newSessionWorld(t)
	w.prepare(t, "acme/api")
	web := filepath.Join(w.work, "acme__api")
	sub := filepath.Join(web, "sub")
	writeFile(t, filepath.Join(sub, "a.txt"), "a\n")
	// the person's global config holds the identity, as session.prefs sets it on the box (a clone holds none)
	t.Setenv("GIT_CONFIG_GLOBAL", w.global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		user, secret, _ := r.BasicAuth()
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+user+":"+secret)
		if strings.HasPrefix(r.URL.Path, "/abox/access/") {
			_ = json.NewEncoder(rw).Encode(gateway.AccessAnswer{Push: sys.AccessVerdict{OK: true}, Change: &sys.AccessVerdict{OK: true}})
			return
		}
		_ = json.NewEncoder(rw).Encode(gateway.DraftAnswer{URL: "https://host.test/acme/api/pull/7"})
	}))
	defer srv.Close()
	gw := gateway.Caller{Base: srv.URL, User: "abox-dev", Secret: []byte("s3")}
	p := PersonPush{FS: sys.OSFS{}, Runner: sys.OSRunner{}, Work: w.work, Dir: sub,
		Access: func(ctx context.Context, slug string, change bool) (sys.RepoAccess, error) {
			a, err := gw.Access(ctx, slug, change)
			return sys.RepoAccess(a), err
		},
		Draft: func(ctx context.Context, slug, head, title, body string) (string, bool, error) {
			a, err := gw.Draft(ctx, gateway.DraftRequest{Slug: slug, Head: head, Title: title, Body: body})
			return a.URL, a.Existing, err
		}}
	res, err := PushAsPerson(context.Background(), p, SessionPushArgs{Title: "From the session", PR: true})
	if err != nil {
		t.Fatal(err)
	}
	if m := res.Members[0]; res.Unit != "acme/api" || m.Result != PushedResult || m.Branch != "abox/from-the-session" ||
		m.Link != "https://host.test/acme/api/pull/7" || m.Draft != DraftOpened {
		t.Fatalf("the person's push: %+v", res)
	}
	if len(seen) != 2 || seen[0] != "GET /abox/access/acme/api?change=1 abox-dev:s3" || !strings.HasPrefix(seen[1], "POST /abox/draft ") {
		t.Fatalf("the gateway was asked: %v", seen)
	}
	p.Dir = filepath.Dir(w.work)
	_, err = PushAsPerson(context.Background(), p, SessionPushArgs{})
	if err == nil || !strings.HasSuffix(err.Error(), "is not in a session folder. "+NotInWork) {
		t.Fatalf("outside ~/work: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(w.work, "notes"), 0o750); err != nil {
		t.Fatal(err)
	}
	p.Dir = filepath.Join(w.work, "notes")
	if _, err = PushAsPerson(context.Background(), p, SessionPushArgs{}); err == nil || !strings.Contains(err.Error(), NotInWork) {
		t.Fatalf("a folder that is no unit: %v", err)
	}
}

// A push that would move a folder asks the repo host first, from where the work is now: a refused member moves nothing
// (the moves wait for the host's answer, as the commits do).
func TestARefusedPushMovesNoFolder(t *testing.T) {
	w := newSessionWorld(t)
	w.clone(t, "acme/web", "acme__web")
	w.sessions(false)
	w.denied = map[string]string{"acme/web": "The box's credential cannot push to acme/web."}
	_, err := sessionPush(context.Background(), w.d, SessionPushArgs{Unit: "shop", Title: "Draft"})
	var e *Error
	if !errors.As(err, &e) || e.Kind != KindRefused || e.Detail != "nothing was pushed.\nacme/web: The box's credential cannot push to acme/web." {
		t.Fatalf("a refused member: %v", err)
	}
	if !exists(filepath.Join(w.work, "acme__web", "draft.txt")) || exists(filepath.Join(w.work, "project.shop")) {
		t.Fatal("a refused push moved a folder")
	}
	w.denied = nil
	res := w.push(t, SessionPushArgs{Unit: "shop", Title: "Draft"})
	if !slices.Equal(res.Moved, []string{"moved ~/work/acme__web to ~/work/project.shop/acme__web"}) {
		t.Fatalf("the push once allowed: %+v", res)
	}
}
