package exttree

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func authServer(t *testing.T) (url string, seen func() []string) {
	t.Helper()
	var mu sync.Mutex
	var auth []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="abox-test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSL_CAINFO", ca)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), auth...)
	}
}

// netrcHome: a HOME whose .netrc and credential helper git must never read for a fetch.
func netrcHome(t *testing.T) (home, mark string) {
	t.Helper()
	home, mark = t.TempDir(), filepath.Join(t.TempDir(), "helper-ran")
	helper := "[credential]\n\thelper = !touch " + mark + "\n"
	for name, body := range map[string]string{".netrc": "default login abox-test password not-a-secret\n",
		".gitconfig": helper, ".config/git/config": helper} {
		file := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	return home, mark
}

func TestAFetchSendsNoLoginOfTheCallersNetrcWhenTheHostAsksForOne(t *testing.T) {
	url, seen := authServer(t)
	_, mark := netrcHome(t)
	for _, ref := range []string{"", "v1", strings.Repeat("e", 40)} {
		parent := t.TempDir()
		_, _, err := Clone(context.Background(), osSession(), GitSource{URL: url + "/acme/x", Ref: ref}, parent)
		if err == nil || !strings.Contains(err.Error(), errNotPublic.Error()) {
			t.Errorf("ref %q: want the refusal %q, got %v", ref, errNotPublic, err)
		}
		if entries, _ := os.ReadDir(parent); len(entries) != 0 {
			t.Errorf("ref %q: the clone's folder (and its empty home) was left behind", ref)
		}
	}
	got := seen()
	if len(got) == 0 {
		t.Fatal("git never reached the host")
	}
	for _, a := range got {
		if a != "" {
			t.Fatalf("git sent a login the host asked for (Authorization %s…): it read the caller's .netrc", strings.Fields(a)[0])
		}
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("the caller's credential helper ran")
	}
}
