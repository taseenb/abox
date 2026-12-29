package sys_test

import (
	"bytes"
	"context"
	"errors"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fetch(t *testing.T, r sys.OSReleases, rawURL string, max int64) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	err := r.Fetch(context.Background(), rawURL, max, &buf)
	return buf.String(), err
}

func TestAReleaseFileIsFetchedFromALocallyServedDirectory(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	writeFile(t, dir+"/hello.txt", "hello release\n")
	got, err := fetch(t, sys.OSReleases{}, srv.URL+"/hello.txt", 1<<20)
	if err != nil || got != "hello release\n" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAReleaseFileIsFetchedOverTLSFromLoopback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("secure\n")) }))
	defer srv.Close()
	got, err := fetch(t, sys.OSReleases{Client: srv.Client()}, srv.URL+"/x", 1<<20)
	if err != nil || got != "secure\n" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestOnlyReleaseHostsAreReachedAndNothingIsSentToOthers(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	for _, raw := range []string{
		"https://evil.example.com/abox",
		"http://github.com/taseenb/abox/releases/download/v1/x", // not https
		"https://github.com.evil.example.com/x",
		"https://evilgithub.com/x",
		"https://github.com:8443/x", // not the https port
		"https://user:pw@github.com/x",
		"ftp://github.com/x",
		"file:///etc/passwd",
		"//github.com/x",
		"",
	} {
		if _, err := fetch(t, sys.OSReleases{}, raw, 1<<20); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("%q: %v", raw, err)
		}
	}
	if hit {
		t.Fatal("a refused URL was fetched")
	}
}

func TestARedirectAwayIsNotFollowed(t *testing.T) {
	elsewhere := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/x", http.StatusFound)
	}))
	defer srv.Close()
	if _, err := fetch(t, sys.OSReleases{}, srv.URL+"/x", 1<<20); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("%v", err)
	}
	if elsewhere {
		t.Fatal("followed")
	}
}

func TestARedirectInsideTheClassIsFollowed(t *testing.T) {
	srv := httptest.NewServer(nil)
	defer srv.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/final", http.StatusFound) })
	mux.HandleFunc("/final", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("arrived")) })
	srv.Config.Handler = mux
	got, err := fetch(t, sys.OSReleases{}, srv.URL+"/start", 1<<20)
	if err != nil || got != "arrived" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAFailedDownloadIsExplained(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if _, err := fetch(t, sys.OSReleases{}, srv.URL+"/abox-1.2.3-tree.tar.gz", 1<<20); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("%v", err)
	}
}

func TestTheDownloadHasASizeCap(t *testing.T) {
	big := strings.Repeat("x", 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(big)) }))
	defer srv.Close()
	if _, err := fetch(t, sys.OSReleases{}, srv.URL+"/x", 4999); err == nil || !strings.Contains(err.Error(), "more than 4999 bytes") {
		t.Fatalf("a declared length past the cap: %v", err)
	}
	if got, err := fetch(t, sys.OSReleases{}, srv.URL+"/x", 5000); err != nil || len(got) != 5000 {
		t.Fatalf("exactly the cap is fine: %d %v", len(got), err)
	}
	stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		for i := 0; i < 50; i++ {
			_, _ = w.Write([]byte(strings.Repeat("y", 1000)))
			w.(http.Flusher).Flush()
		}
	}))
	defer stream.Close()
	if _, err := fetch(t, sys.OSReleases{}, stream.URL+"/x", 10_000); err == nil || !strings.Contains(err.Error(), "more than 10000 bytes") {
		t.Fatalf("an endless body: %v", err)
	}
}

func TestADownloadEndsWithItsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var buf bytes.Buffer
	if err := (sys.OSReleases{}).Fetch(ctx, srv.URL+"/x", 1<<20, &buf); err == nil {
		t.Fatal("a download that outlives its context must fail")
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheLatestReleaseIsWhereTheRedirectGoes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/tag/v1.2.3", http.StatusFound) })
	mux.HandleFunc("/plain", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("no redirect here")) })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example.com/tag/v9", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	got, err := sys.OSReleases{}.Latest(context.Background(), srv.URL+"/latest")
	if err != nil || got != srv.URL+"/tag/v1.2.3" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := (sys.OSReleases{}).Latest(context.Background(), srv.URL+"/plain"); err == nil || !strings.Contains(err.Error(), "did not redirect") {
		t.Fatalf("%v", err)
	}
	if _, err := (sys.OSReleases{}).Latest(context.Background(), srv.URL+"/away"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("%v", err)
	}
	if _, err := (sys.OSReleases{}).Latest(context.Background(), "https://evil.example.com/latest"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("%v", err)
	}
}

// A 404 is ErrReleaseNotFound (a private repository answers 404 to a request without a token).
func TestA404IsReleaseNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/broken", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "oops", http.StatusInternalServerError) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if _, err := fetch(t, sys.OSReleases{}, srv.URL+"/missing", 1<<20); !errors.Is(err, sys.ErrReleaseNotFound) || !strings.Contains(err.Error(), "answered 404 not found") {
		t.Errorf("fetch: %v", err)
	}
	if _, err := (sys.OSReleases{}).Latest(context.Background(), srv.URL+"/missing"); !errors.Is(err, sys.ErrReleaseNotFound) || !strings.Contains(err.Error(), "did not redirect") {
		t.Errorf("latest: %v", err)
	}
	if _, err := fetch(t, sys.OSReleases{}, srv.URL+"/broken", 1<<20); err == nil || errors.Is(err, sys.ErrReleaseNotFound) {
		t.Errorf("a 500 is not a 404: %v", err)
	}
	if _, err := (sys.OSReleases{}).Latest(context.Background(), srv.URL+"/broken"); err == nil || errors.Is(err, sys.ErrReleaseNotFound) {
		t.Errorf("a 500 is not a 404: %v", err)
	}
}

func ghDownloads(r *systest.FakeRunner, files map[string]string, dirs *[]string) {
	r.On("gh", "release", "download").Responds(func(c sys.Cmd) sys.Result {
		var dir, file string
		for i := 0; i+1 < len(c.Args); i++ {
			switch c.Args[i] {
			case "--dir":
				dir = c.Args[i+1]
			case "--pattern":
				file = c.Args[i+1]
			}
		}
		*dirs = append(*dirs, dir)
		body, ok := files[c.Args[2]+"/"+file]
		if !ok {
			return sys.Result{ExitCode: 1, Stderr: []byte("release not found\nmore detail\n")}
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
			return sys.Result{ExitCode: 1, Stderr: []byte(err.Error())}
		}
		return sys.Result{}
	})
}

func TestGHFetchesAReleaseFileAsGitHubWould(t *testing.T) {
	r := &systest.FakeRunner{}
	var dirs []string
	ghDownloads(r, map[string]string{"v1.2.3/SHA256SUMS": "sums\n", "v1.2.3/abox_1.2.3_linux_amd64": "binary"}, &dirs)
	g := sys.GHReleases{Runner: r, FS: sys.OSFS{}}
	var buf bytes.Buffer
	if err := g.Fetch(context.Background(), "https://github.com/o/r/releases/download/v1.2.3/SHA256SUMS", 100, &buf); err != nil || buf.String() != "sums\n" {
		t.Fatalf("%q %v", buf.String(), err)
	}
	if want := "gh release download v1.2.3 --repo github.com/o/r --pattern SHA256SUMS --dir "; !strings.HasPrefix(r.Calls()[0], want) {
		t.Fatalf("%v", r.Calls())
	}
	if err := g.Fetch(context.Background(), "https://github.com/o/r/releases/download/v1.2.3/abox_1.2.3_linux_amd64", 5, io.Discard); err == nil || !strings.Contains(err.Error(), "more than 5 bytes") {
		t.Fatalf("the cap: %v", err)
	}
	if err := g.Fetch(context.Background(), "https://github.com/o/r/releases/download/v9.9.9/SHA256SUMS", 100, io.Discard); err == nil || !strings.Contains(err.Error(), "release not found") || strings.Contains(err.Error(), "more detail") {
		t.Fatalf("gh's own first line: %v", err)
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("%s is left behind (%v)", d, err)
		}
	}
}

func TestGHIsAskedOnlyForReleaseAddresses(t *testing.T) {
	r := &systest.FakeRunner{}
	g := sys.GHReleases{Runner: r, FS: sys.OSFS{}}
	for _, raw := range []string{
		"http://github.com/o/r/releases/download/v1/x",
		"https://evil.example.com/o/r/releases/download/v1/x",
		"https://github.com:8443/o/r/releases/download/v1/x",
		"https://u:p@github.com/o/r/releases/download/v1/x",
		"https://github.com/o/r/releases/download/v1/x?y=1",
		"https://github.com/o/r/releases/download/v1/*",
		"https://github.com/o/r/releases/download/--repo/x",
		"https://github.com/o/r/releases/download/v1/-x",
		"https://github.com/o/r/releases/download/v1/a/b",
		"https://github.com/-o/r/releases/download/v1/x",
		"https://github.com/o/r/archive/v1/x",
		"https://github.com/o/r/releases/latest",
		"http://127.0.0.1:8/download/v1/x",
	} {
		if err := g.Fetch(context.Background(), raw, 10, io.Discard); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("fetch %s: %v", raw, err)
		}
	}
	for _, raw := range []string{"https://github.com/o/r/releases/download/v1/x", "https://evil.example.com/o/r/releases/latest", "https://github.com/o/r/releases/latest/x"} {
		if _, err := g.Latest(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("latest %s: %v", raw, err)
		}
	}
	if calls := r.Calls(); len(calls) != 0 {
		t.Fatalf("gh ran: %v", calls)
	}
}

func TestGHNamesTheNewestRelease(t *testing.T) {
	r := &systest.FakeRunner{}
	r.On("gh", "release", "view").Once().Prints(`{"tagName":"v1.2.3"}` + "\n")
	r.On("gh", "release", "view").Once().Prints(`{"tagName":"--evil"}`)
	r.On("gh", "release", "view").Once().Exits(1).Complains("release not found\n")
	g := sys.GHReleases{Runner: r, FS: sys.OSFS{}}
	got, err := g.Latest(context.Background(), "https://github.com/o/r/releases/latest")
	if err != nil || got != "https://github.com/o/r/releases/tag/v1.2.3" {
		t.Fatalf("%q %v", got, err)
	}
	if r.Calls()[0] != "gh release view --repo github.com/o/r --json tagName" {
		t.Fatalf("%v", r.Calls())
	}
	if _, err := g.Latest(context.Background(), "https://github.com/o/r/releases/latest"); err == nil {
		t.Fatal("a tag that is not a plain name is refused")
	}
	if _, err := g.Latest(context.Background(), "https://github.com/o/r/releases/latest"); err == nil || !strings.Contains(err.Error(), "release not found") {
		t.Fatalf("%v", err)
	}
}

// `gh auth status` output names the account and goes nowhere.
func TestGHSignedInIsWhatAuthStatusSays(t *testing.T) {
	for name, c := range map[string]struct {
		rule func(r *systest.FakeRunner)
		want bool
	}{
		"signed in": {func(r *systest.FakeRunner) {
			r.On("gh", "auth", "status").Prints("Logged in to github.com account someone\n")
		}, true},
		"not signed in": {func(r *systest.FakeRunner) { r.On("gh", "auth", "status").Exits(1) }, false},
		"no gh":         {func(r *systest.FakeRunner) { r.On("gh", "auth", "status").Fails(sys.ErrNotFound) }, false},
	} {
		r := &systest.FakeRunner{}
		c.rule(r)
		if got := (sys.GHReleases{Runner: r, FS: sys.OSFS{}}).SignedIn(context.Background()); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
		calls := r.Recorded()
		if len(calls) != 1 || calls[0].Cmd.Describe() != "gh auth status --hostname github.com" || !calls[0].Cmd.Quiet {
			t.Errorf("%s: %v", name, r.Calls())
		}
	}
}
