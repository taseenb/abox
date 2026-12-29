package repoflow

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/sys"
)

// repos add's refusal names the credential in the provider's words, and never
// reads its kind; a revision-1 provider (no credential) gets the core's word.
func TestTheRefusalNamesTheCredentialInTheProvidersWords(t *testing.T) {
	no := sys.AccessVerdict{Why: "Install the GitHub App on o/ro."}
	for _, c := range []struct {
		a    sys.RepoAccess
		want string
	}{
		{sys.RepoAccess{Push: no, Login: "abox[bot]", Kind: "app", Credential: "The box's GitHub App"},
			"GitHub refused o/ro. The box's GitHub App acts as abox[bot], and abox[bot] cannot push to o/ro. Install the GitHub App on o/ro. Nothing was changed"},
		{sys.RepoAccess{Push: no, Login: "abox[bot]", Kind: "app"},
			"GitHub refused o/ro. The box's credential acts as abox[bot], and abox[bot] cannot push to o/ro. Install the GitHub App on o/ro. Nothing was changed"},
		{sys.RepoAccess{Push: no, Kind: "classic", Credential: "The box's token"},
			"GitHub refused o/ro. The box's token cannot push to o/ro. Install the GitHub App on o/ro. Nothing was changed"},
	} {
		if got := cannotPush("GitHub", "o/ro", c.a).Error(); got != c.want {
			t.Errorf("%+v:\n got %q\nwant %q", c.a, got, c.want)
		}
	}
}
