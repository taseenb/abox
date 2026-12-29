package box_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/clitest"
)

// The name rules' answers to these inputs are testdata/golden/seam.txt (-update rewrites it).
func seamInputs() (names, ids, refs []string) {
	return []string{"gh_token", "llm_api_key", "opencode_server_password", "hindsight_db_password", "provider_deepseek", "provider_my.x-y", "a_b_c"},
		[]string{"deepseek", "moonshotai-cn", "a1", "x.y", "", "Deep", "a_b", "-x", ".x", "a b", "a/b", "ö", "aö", "é1"},
		[]string{"groq/openai/gpt-oss-20b", "deepseek/flash", "noslash", "/x", "x/"}
}

func TestTheNameRulesAreTheirGolden(t *testing.T) {
	names, ids, refs := seamInputs()
	var got []string
	for _, n := range names {
		got = append(got, "file "+n+" "+box.CredentialFile(n)+" /r/etc/credstore.encrypted/"+box.CredentialFile(n))
	}
	for _, id := range ids {
		v := "invalid"
		if box.ValidProviderID(id) {
			v = "valid"
		}
		got = append(got, "id ["+id+"] "+v)
	}
	for _, r := range refs {
		p, _ := box.SplitModelRef(r)
		got = append(got, "ref ["+r+"] ["+p+"]")
	}
	clitest.Golden(t, "seam.txt", strings.Join(got, "\n")+"\n")
}
