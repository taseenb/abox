package gatewaycmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
	"github.com/taseenb/abox/cli/internal/gateway"
)

var draftSecret = strings.Repeat("0123456789abcdef", 2)

// The helper posts the draft with the account's secret from its own .git-credentials (never an argument) and prints
// the URL; a refusal is the gateway's words, never the secret.
func TestGatewayDraftPostsWithTheStoredSecret(t *testing.T) {
	var got gateway.DraftRequest
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "abox-dev" || pass != draftSecret || r.Method != http.MethodPost {
			http.Error(w, "only the person's account may use the gateway", http.StatusForbidden)
			return
		}
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &got)
		if status != http.StatusOK {
			http.Error(w, "the draft's head \"main\" is the default branch", status)
			return
		}
		_ = json.NewEncoder(w).Encode(gateway.DraftAnswer{URL: "https://host.test/acme/web/pull/3"})
	}))
	defer srv.Close()
	prev := gatewayBase
	gatewayBase = func() string { return srv.URL }
	defer func() { gatewayBase = prev }()

	home := t.TempDir()
	// the person's other stored credential first, where git's store puts it
	other := "https://someone:tok3n@github.example\n"
	if err := os.WriteFile(filepath.Join(home, box.GatewayCredentialsFile), append([]byte(other), box.GatewayStoreLine("abox-dev", []byte(draftSecret))...), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		h := clitest.New(map[string]string{"ABOX_ROOT": t.TempDir(), "ABOX_TEST": "1", "HOME": home, "USER": "abox-dev"})
		h.Env.In = strings.NewReader("the body\n")
		reg := cli.NewRegistry()
		RegisterDraft(reg)
		code := h.Run(reg, args...)
		return code, h.Out.String() + h.Err.String()
	}
	code, out := run("gateway", "draft", "--slug", "acme/web", "--head", "abox/x", "--title", "Fix it")
	if code != 0 || out != "https://host.test/acme/web/pull/3\n" || got != (gateway.DraftRequest{Slug: "acme/web", Head: "abox/x", Title: "Fix it", Body: "the body\n"}) {
		t.Fatalf("draft: %d %q %+v", code, out, got)
	}
	status = http.StatusBadRequest
	code, out = run("gateway", "draft", "--slug", "acme/web", "--head", "main", "--title", "Fix it")
	if code != 1 || !strings.Contains(out, `the gateway refused the draft: the draft's head "main" is the default branch`) || strings.Contains(out, draftSecret) {
		t.Fatalf("refused: %d %q", code, out)
	}
	if code, out := run("gateway", "draft", "--slug", "acme/web"); code != 2 || !strings.Contains(out, "gateway draft takes --slug, --head and --title") {
		t.Fatalf("usage: %d %q", code, out)
	}
	if err := os.Remove(filepath.Join(home, box.GatewayCredentialsFile)); err != nil {
		t.Fatal(err)
	}
	if code, out := run("gateway", "draft", "--slug", "acme/web", "--head", "abox/x", "--title", "T"); code != 1 ||
		!strings.Contains(out, "the person's account has no gateway secret. Run sudo abox upgrade to make it again") {
		t.Fatalf("no secret: %d %q", code, out)
	}
	if err := os.WriteFile(filepath.Join(home, box.GatewayCredentialsFile), []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := run("gateway", "draft", "--slug", "acme/web", "--head", "abox/x", "--title", "T"); code != 1 ||
		!strings.Contains(out, "the person's .git-credentials holds no gateway secret. Run sudo abox upgrade") || strings.Contains(out, "tok3n") {
		t.Fatalf("no gateway line: %d %q", code, out)
	}
}
