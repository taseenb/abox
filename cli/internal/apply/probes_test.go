package apply

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

func TestProbesRecordedAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	getenv := func(k string) string {
		if k == "ABOX_ROOT" {
			return root
		}
		return ""
	}
	p, err := box.PathsFromEnv(getenv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const n = 24
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}, Getenv: getenv, Out: io.Discard, Err: io.Discard,
				Now: time.Now}
			b := New(context.Background(), s, p, false)
			b.SetProbe(fmt.Sprintf("cred_%02d", i), box.ProbeRecord{})
		}()
	}
	wg.Wait()
	if got := len(ReadProbes(sys.OSFS{}, p).Probes); got != n {
		t.Fatalf("%d of %d records kept", got, n)
	}
	if info, err := os.Lstat(ProbesPath(p) + ".lock"); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the lock file: %v %v", info, err)
	}
}

// The repo host's record: verdict from the rows, the first failure's (else warning's) words, expiry from its row's
// date, the App's slug from its bot's login.
func TestTheRepoHostsRecord(t *testing.T) {
	at := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	r := HostProbe(at, sys.HostHealth{Auth: "token", Login: "bot"}, []sys.HostCheck{
		{Name: "github credential", Level: "ok", Text: "sealed; token accepted (login bot)"},
		{Name: "github token expiry", Level: "warn", Text: "expires in 3 day(s) (2026-11-16 12:00:00 UTC); Run sudo abox github token to replace the token."},
		{Name: "token reach", Level: "warn", Text: "the token can push to 2 repositories abox does not manage: a/b, c/d"}}, nil)
	if r.OK == nil || !*r.OK || r.Verdict != box.ProbeOK || r.Login != "bot" || r.App != "" || r.Expires != "2026-11-16 12:00:00 UTC" ||
		r.ExpiresInDays == nil || *r.ExpiresInDays != 3 || r.At != "2026-11-13T12:00:00Z" || !strings.HasPrefix(r.Note, "github token expiry: expires in 3 day(s)") {
		t.Errorf("%+v", r)
	}
	for text, days := range map[string]int{"the expiry date (2026-11-11 12:00:00 UTC) has passed; rotate": -2,
		"expires in less than a day (2026-11-13 14:00:00 -0700); rotate": 0, "expires in 30 days (2026-12-13T12:00:00Z)": 30} {
		_, n := expiryOf(text, at)
		if n == nil || *n != days {
			t.Errorf("%q: %v", text, n)
		}
	}
	if date, n := expiryOf("no date here (none)", at); date != "" || n != nil {
		t.Errorf("no date: %q %v", date, n)
	}
	r = HostProbe(at, sys.HostHealth{Auth: "app", Login: "abox-test[bot]"}, []sys.HostCheck{
		{Name: "github credential", Level: "ok", Text: "sealed; App key accepted (app abox-test, acting as abox-test[bot])"},
		{Name: "github app install", Level: "warn", Text: "on 1 of 2 enabled repositories"},
		{Name: "github app permissions", Level: "fail", Text: "the App lacks issues"},
		{Name: "installation reach", Level: "fail", Text: "a second failure"}},
		[]box.ProbeRepo{{Slug: "alice/site", State: box.ProbeOK}, {Slug: "alice/api", State: "no-access"}})
	if *r.OK || r.Verdict != box.ProbeFailed || r.App != "abox-test" || r.Note != "github app permissions: the App lacks issues" || r.ExpiresInDays != nil ||
		len(r.Repos) != 2 || r.Repos[0].Slug != "alice/api" {
		t.Errorf("%+v", r)
	}
}

// The doctor's per-repository answers as record states; unanswered repositories are left out.
func TestTheRepoHostsRepoStates(t *testing.T) {
	refused := func(text string) error {
		return &sys.RepoHostError{Op: "repo-host@1 repo", Status: 404, Kind: "refused", Text: text}
	}
	for _, c := range []struct {
		name   string
		st     sys.RepoState
		err    error
		access *sys.RepoAccess
		want   string
	}{
		{"exists", sys.RepoState{Slug: "a/b", Exists: true}, nil, nil, box.ProbeOK},
		{"exists, can push", sys.RepoState{Slug: "a/b", Exists: true}, nil, &sys.RepoAccess{Push: sys.AccessVerdict{OK: true}}, box.ProbeOK},
		{"exists, cannot push", sys.RepoState{Slug: "a/b", Exists: true}, nil, &sys.RepoAccess{Push: sys.AccessVerdict{Why: "Give x write access."}}, "no-push"},
		{"unseen", sys.RepoState{Slug: "a/b"}, nil, nil, "no-access"},
		{"unseen, no push", sys.RepoState{Slug: "a/b"}, nil, &sys.RepoAccess{}, "no-access"},
		{"refused", sys.RepoState{}, refused("the GitHub App is not installed on a/b"), nil, "no-access"},
		{"app not on it", sys.RepoState{}, refused("the GitHub App is not installed on a/b"), nil, "no-access"},
		{"rate limited", sys.RepoState{}, &sys.RepoHostError{Kind: "rate", Text: "slow down"}, nil, ""},
		{"no answer", sys.RepoState{}, errors.New("dial: no socket"), nil, ""},
	} {
		r, ok := HostRepo("a/b", c.st, c.err, c.access)
		if ok != (c.want != "") || (ok && r != (box.ProbeRepo{Slug: "a/b", State: c.want})) {
			t.Errorf("%s: %+v %v, want %q", c.name, r, ok, c.want)
		}
	}
}
