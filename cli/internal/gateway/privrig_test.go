package gateway

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// TestPrivilegedRig is the repository host of the privileged suite's person section (tests/privileged.test.sh), not a
// check of its own: with $ABOX_PRIVILEGED_RIG naming the fake host's socket and $ABOX_PRIVILEGED_RIG_ROOT a folder
// holding the bare repository acme/web.git (one commit on main), it serves that folder with git http-backend behind
// Basic auth on 127.0.0.1 and contracttest.RepoHostFake on the socket, until SIGTERM. The suite builds it with
// `go test -c` and stops it.
func TestPrivilegedRig(t *testing.T) {
	sock, root := os.Getenv("ABOX_PRIVILEGED_RIG"), os.Getenv("ABOX_PRIVILEGED_RIG_ROOT")
	if sock == "" || root == "" {
		t.Skip("the privileged suite's rig: $ABOX_PRIVILEGED_RIG and $ABOX_PRIVILEGED_RIG_ROOT unset")
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	const password = "privileged-rig-upstream-password"
	backend := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, InheritEnv: []string{"PATH"},
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + root}}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if _, pass, ok := req.BasicAuth(); !ok || pass != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			http.Error(w, "bad credentials", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, req)
	}))
	defer up.Close()
	host := &contracttest.RepoHostFake{Repos: []contracttest.FakeRepo{{Slug: testSlug, DefaultBranch: "main", CanPush: true}},
		Remote: up.URL, Password: password}
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	contracttest.Serve(t, sock, host)
	t.Logf("the rig serves %s on %s", root, sock)
	<-ctx.Done()
}
