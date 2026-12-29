package extflow

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/taseenb/abox/cli/internal/exttree"
	"github.com/taseenb/abox/cli/internal/sys"
	"github.com/taseenb/abox/cli/internal/sys/systest"
)

// The box's answer is taken only for the tree that was sent.
func TestAClientsTreeIsCheckedPackedAndMatchedToTheBoxsAnswer(t *testing.T) {
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: &systest.FakeRunner{}}
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "outside", "outside-hello"))
	if err != nil {
		t.Fatal(err)
	}
	out, refused, err := ToSend(t.Context(), s, dir, "", []string{"x=1"}, "outside-hello")
	if err != nil || refused != nil {
		t.Fatalf("%v %+v", err, refused)
	}
	sent := `{"kind":"dir","location":"outside-hello","digest":"` + out.Digest + `"}`
	if want := []string{"--from", "-", "--source-json", sent, "--for", "outside-hello", "--set", "x=1"}; !slices.Equal(out.Args, want) {
		t.Errorf("the stage's arguments: %q", out.Args)
	}
	tree, err := exttree.FromTar(bytes.NewReader(out.Packed))
	if err != nil || tree.Digest != out.Digest || out.Location != "outside-hello" || out.Files != len(tree.Files) || out.Files == 0 {
		t.Fatalf("the tree packed: %v %s %+v", err, tree.Digest, out)
	}

	answer := func(c Consent) []byte { data, _ := json.Marshal(c); return data }
	if c, err := out.Received(answer(Consent{OK: true, ID: "outside-hello", Digest: out.Digest})); err != nil || c.ID != "outside-hello" {
		t.Errorf("the box's consent: %+v %v", c, err)
	}
	other := "sha256:" + strings.Repeat("0", 64)
	if _, err := out.Received(answer(Consent{OK: true, Digest: other})); err == nil ||
		err.Error() != "the box staged "+other+", but this client sent "+out.Digest+", so nothing was changed" {
		t.Errorf("another tree staged: %v", err)
	}
	if c, err := out.Received([]byte(`{"ok":false,"problems":["p"]}`)); err != nil || c.OK || !slices.Equal(c.Problems, []string{"p"}) {
		t.Errorf("a refusal: %+v %v", c, err)
	}
	if _, err := out.Received([]byte("abox: no such command")); err == nil || !strings.Contains(err.Error(), "is not what this client expects") {
		t.Errorf("no JSON: %v", err)
	}

	bad := filepath.Join(t.TempDir(), "outside-hello")
	if err := os.CopyFS(bad, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "extension.json"), []byte(`{"id": "outside-hello"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, refused, err = ToSend(t.Context(), s, bad, "", nil, "")
	if err != nil || out != nil || refused == nil || refused.OK || len(refused.Problems) == 0 || refused.Digest == "" || refused.Notes != nil {
		t.Fatalf("refused here: %+v %+v %v", out, refused, err)
	}
}

// A git URL read on a client gets no login from the admin's ~/.netrc, even when the host asks (401).
func TestAClientsGitFetchSendsNoLoginOfTheAdminsNetrc(t *testing.T) {
	var mu sync.Mutex
	var auth []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="abox-test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	ca, home := filepath.Join(t.TempDir(), "ca.pem"), t.TempDir()
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".netrc"), []byte("default login abox-test password not-a-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSL_CAINFO", ca)
	t.Setenv("HOME", home)
	s := sys.Session{FS: sys.OSFS{NoSync: true}, Runner: sys.OSRunner{}, Getenv: os.Getenv}
	out, refused, err := ToSend(t.Context(), s, srv.URL+"/acme/x@v1", "", nil, "")
	if err == nil || out != nil || refused != nil || !strings.Contains(err.Error(), "only public repositories") {
		t.Fatalf("want the refusal of a repository that is not public, got %+v %+v %v", out, refused, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auth) == 0 {
		t.Fatal("git never reached the host")
	}
	for _, a := range auth {
		if a != "" {
			t.Fatal("git sent the login of the admin's .netrc to a host that asked for one")
		}
	}
}
