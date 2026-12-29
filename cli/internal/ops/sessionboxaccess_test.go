package ops

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// Root's preflight asks the repo host's access read; a host without it answers from repo's can_push; a refused
// credential names the doctor (the client rewrites `sudo abox`).
func TestTheBoxPreflightAsksTheRepoHost(t *testing.T) {
	t.Parallel()
	d, root := world(t)
	fake := &contracttest.RepoHostFake{
		Repos: []contracttest.FakeRepo{{Slug: "acme/web", DefaultBranch: "main", CanPush: true}, {Slug: "acme/api", DefaultBranch: "main"}},
		Access: map[string]contracttest.FakeAccess{
			"acme/api": {Push: contracttest.FakeVerdict{Why: "The token is read-only. Give it Contents: write in the host's settings."}},
		},
		SlugErrors: map[string]contracttest.FakeError{"acme/gone": {Status: http.StatusUnauthorized, Kind: "auth", Error: "bad credentials"}},
	}
	contracttest.BindRepoHost(t, root, fake)
	access := boxAccess(d)
	ctx := context.Background()
	if why, answered := access(ctx, "acme/web", true); why != "" || !answered {
		t.Fatalf("acme/web: %q", why)
	}
	// the credential in the provider's words (repo-host@1 revision 2), as repos add's refusal names it (In-6)
	if why, answered := access(ctx, "acme/api", false); !answered || why != "The box's token cannot push to acme/api. The token is read-only. Give it Contents: write in the host's settings." {
		t.Fatalf("acme/api: %q", why)
	}
	// a provider built for revision 1 names no credential: the core's word
	fake.Revision1 = true
	if why, answered := access(ctx, "acme/api", false); !answered || why != "The box's credential cannot push to acme/api. The token is read-only. Give it Contents: write in the host's settings." {
		t.Fatalf("acme/api, a revision-1 provider: %q", why)
	}
	fake.Revision1 = false
	// a failed read is not an answer (the first clone says nothing of it)
	if why, answered := access(ctx, "acme/gone", false); answered || !strings.HasSuffix(why, " refused the box's credential. Run sudo abox doctor to see why.") {
		t.Fatalf("a refused credential: %q", why)
	}
	fake.NoAccess = true
	if why, answered := access(ctx, "acme/api", true); !answered || why != "The box's credential cannot push to acme/api." {
		t.Fatalf("a host without the read: %q", why)
	}
	if why, _ := access(ctx, "acme/web", true); why != "" {
		t.Fatalf("a host without the read, acme/web: %q", why)
	}
}

// With no repo host the preflight says the one wording, the catalog's repo hosts named (never ext add ID).
func TestTheBoxPreflightWithNoRepoHostNamesTheCatalogs(t *testing.T) {
	t.Parallel()
	d, _ := world(t)
	repo, err := filepath.Abs("../../../extensions")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d.P.Tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, filepath.Join(d.P.Tree, "extensions")); err != nil {
		t.Fatal(err)
	}
	if why, answered := boxAccess(d)(context.Background(), "acme/web", true); answered || why != "This box has no repo host to ask. Run sudo abox ext add github to add one." {
		t.Fatalf("%v %q", answered, why)
	}
}
