package deploy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The box's installer offers the repositories' wizard only to a box with no repository whose repo host answers: with no
// repo host, repos add cannot run, and one that is not connected or refuses names what to do first.
func TestTheBoxOffersTheWizardOnlyWhenTheRepoHostAnswers(t *testing.T) {
	forge := `{"id":"forge","version":"1.0.0","name":"Forge","description":"d","icon":"icon.png",
		"ops":{"set_key":{"summary":"s","write":true,"seals":["forge_key"],"args":{"key":{"type":"secret","description":"d"}}}},
		"credentials":{"forge_key":{"supplied":true,"set_by":"set_key"}},
		"setup":{"title":"Connect Forge","choose":"How?","choices":[{"label":"A key","steps":[{"op":"set_key","ask":["key"]}]}]}}`
	for _, c := range []struct {
		name, repos  string
		host, sealed bool
		health       contracttest.FakeError
		offer        bool
		first        string
	}{
		{name: "no repo host", repos: `[]`},
		{name: "not connected", repos: `[]`, host: true,
			first: "The box is not connected to forge yet. Run sudo abox ext setup forge, then add a repository with sudo abox repos add"},
		{name: "refused", repos: `[]`, host: true, sealed: true, health: contracttest.FakeError{Kind: "auth", Error: "the key was revoked"},
			first: "forge cannot serve a repository yet: the key was revoked. Once it can, add a repository with sudo abox repos add"},
		{name: "answers", repos: `[]`, host: true, sealed: true, offer: true},
		{name: "a repository", repos: `[{"slug":"a/b"}]`, host: true, sealed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			p, err := box.PathsFromEnv(func(k string) string { return map[string]string{"ABOX_ROOT": root, "ABOX_TEST": "1"}[k] }, nil)
			if err != nil {
				t.Fatal(err)
			}
			write := func(path, text string) {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write(p.ConfigDeployed, `{"schema_version":4,"repos":`+c.repos+`,"extensions":{"forge":{}}}`)
			write(p.Instance, `{"schema":"abox/instance@1","schema_version":1,"extensions":{"forge":{"v":3,"origin":"abox","version":"1.0.0","status":"installed","manifest":`+forge+`}}}`)
			if c.sealed {
				write(filepath.Join(p.Credstore, box.CredentialFile("forge_key")), "sealed")
			}
			if c.host {
				fake := &contracttest.RepoHostFake{Health: contracttest.FakeHealth{Auth: "token", Login: "octo"}}
				if c.health.Kind != "" {
					fake.Errors = map[string]contracttest.FakeError{"/health": c.health}
				}
				contracttest.BindRepoHost(t, root, fake)
			}
			offer, first := offersRepos(context.Background(), sys.OSFS{NoSync: true}, p)
			if offer != c.offer || first != c.first {
				t.Errorf("offer %v, first %q; want %v, %q", offer, first, c.offer, c.first)
			}
		})
	}
}
