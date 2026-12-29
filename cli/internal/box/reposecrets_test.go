package box

import (
	"crypto/rand"
	"encoding/json"
	"github.com/taseenb/abox/cli/internal/secret"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The name is a hash of the repository and the variable, within every credential naming rule.
func TestRepoSecretCredentialIsStableAndWithinTheNamingRules(t *testing.T) {
	a := RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")
	if a != RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY") || len(a) != len("secret_")+16 || !strings.HasPrefix(a, "secret_") {
		t.Fatalf("credential %q", a)
	}
	if a == RepoSecretCredential("acme/api", "STRIPE_SECRET_KEY") || a == RepoSecretCredential("acme/web", "STRIPE_API_KEY") {
		t.Error("two secrets share a credential")
	}
	if f := CredentialFile(a); f != "abox-secret-"+a[len("secret_"):]+".cred" {
		t.Errorf("file %q", f)
	}
}

func TestRepoSecretRecordsAreUpsertedAndRemovedByRepositoryAndName(t *testing.T) {
	in := &Instance{Schema: InstanceSchema, SchemaVersion: 1}
	web := RepoSecret{Repo: "acme/web", Name: "STRIPE_SECRET_KEY", Class: ClassSecret, Credential: "secret_1", Hosts: []string{"api.stripe.com"},
		Placeholder: "sk_test_ABOXPHx", CreatedAt: "t1", UpdatedAt: "t1"}
	plain := RepoSecret{Repo: "acme/web", Name: "STRIPE_ACCOUNT", Class: ClassPlain, CreatedAt: "t1", UpdatedAt: "t1"}
	other := web
	other.Repo = "acme/api"
	for _, r := range []RepoSecret{web, plain, other} {
		in.SetRepoSecret(r)
	}
	web.UpdatedAt = "t2"
	in.SetRepoSecret(web)
	got := in.RepoSecrets
	if len(got) != 3 || got[0].UpdatedAt != "t2" || got[0].Hosts[0] != "api.stripe.com" || got[2].Repo != "acme/api" {
		t.Fatalf("%+v", got)
	}
	data, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `{
      "repo": "acme/web",
      "name": "STRIPE_ACCOUNT",
      "class": "plain",
      "created_at": "t1",
      "updated_at": "t1"
    }`) {
		t.Errorf("record:\n%s", data)
	}
	in.RemoveRepoSecret("acme/web", "STRIPE_SECRET_KEY")
	if len(in.RepoSecrets) != 2 || in.RepoSecrets[0].Name != "STRIPE_ACCOUNT" {
		t.Errorf("%+v", in.RepoSecrets)
	}
	data, _ = in.Marshal()
	back, err := ReadInstance(data)
	if err != nil || len(back.RepoSecrets) != 2 || back.RepoSecrets[1].Repo != "acme/api" {
		t.Errorf("%v %+v", err, back)
	}
	if none, err := ReadInstance([]byte(`{"schema":"abox/instance@1"}`)); err != nil || len(none.RepoSecrets) != 0 {
		t.Errorf("%v %v", err, none)
	}
	if _, err := ReadInstance([]byte(`{"repo_secrets": {"x": 1}}`)); err == nil {
		t.Error("an object was read as the list")
	}
}

func TestEnvNameVectors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "env-name-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Vectors []struct {
			Name      string `json:"name"`
			Provider  bool   `json:"provider_env"`
			RepoValue bool   `json:"repo_value"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(data, &v); err != nil || len(v.Vectors) < 30 {
		t.Fatalf("%v (%d vectors)", err, len(v.Vectors))
	}
	for _, x := range v.Vectors {
		if got := envName.MatchString(x.Name) && !isReservedEnv(x.Name); got != x.Provider {
			t.Errorf("%s as a provider's variable: %v, the vectors say %v", x.Name, got, x.Provider)
		}
		if got := RepoValueNameProblem(x.Name) == ""; got != x.RepoValue {
			t.Errorf("%s as a repository value: %v (%s), the vectors say %v", x.Name, got, RepoValueNameProblem(x.Name), x.RepoValue)
		}
	}
}

// A name under a harness's env_prefixes is reserved (but a provider's own key variable); the runner answers the same.
func TestHarnessEnvPrefixVectors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "env-name-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Harness struct {
			Prefixes []string `json:"prefixes"`
			Keys     []string `json:"keys"`
			Vectors  []struct {
				Name      string `json:"name"`
				Provider  string `json:"provider"`
				Env       bool   `json:"provider_env"`
				RepoValue bool   `json:"repo_value"`
			} `json:"vectors"`
		} `json:"harness"`
	}
	if err := json.Unmarshal(data, &v); err != nil || len(v.Harness.Vectors) < 8 {
		t.Fatalf("%v (%d vectors)", err, len(v.Harness.Vectors))
	}
	for _, x := range v.Harness.Vectors {
		if got := !HarnessEnvReserved(x.Name, x.Provider, v.Harness.Prefixes, v.Harness.Keys); got != x.Env {
			t.Errorf("%s as provider %s's variable: %v, the vectors say %v", x.Name, x.Provider, got, x.Env)
		}
		if got := !HarnessEnvReserved(x.Name, "", v.Harness.Prefixes, v.Harness.Keys) && RepoValueNameProblem(x.Name) == ""; got != x.RepoValue {
			t.Errorf("%s as a repository value: %v, the vectors say %v", x.Name, got, x.RepoValue)
		}
	}
	// the release's harnesses' prefixes reach the box's own rules
	if got := HarnessEnvPrefixes(); !slices.Equal(got, v.Harness.Prefixes) {
		t.Fatalf("the release's prefixes %v, the vectors' %v", got, v.Harness.Prefixes)
	}
	// the keys a repository value may use under them are the secrets catalog's
	if got := HarnessEnvKeys(); !slices.Equal(got, v.Harness.Keys) {
		t.Fatalf("the release's keys %v, the vectors' %v", got, v.Harness.Keys)
	}
	for _, name := range []string{"ANTHROPIC_BASE_URL", "CLAUDE_CONFIG_DIR"} {
		if RepoValueNameProblem(name) == "" {
			t.Errorf("a repository value %s is accepted", name)
		}
	}
	for _, c := range []struct {
		id, name string
		ok       bool
	}{{"anthropic", "ANTHROPIC_API_KEY", true}, {"anthropic", "ANTHROPIC_BASE_URL", false}, {"gw", "CLAUDE_CONFIG_DIR", false}, {"gw", "GW_KEY", true}} {
		doc, _ := ParseDoc([]byte(`{"schema_version":4,"providers":{"` + c.id + `":{"env":["` + c.name + `"]}}}`))
		bad := false
		for _, p := range Validate(doc) {
			bad = bad || (p.Path == "providers."+c.id+".env" && strings.Contains(p.Message, c.name))
		}
		if bad == c.ok {
			t.Errorf("providers.%s.env %s: refused %v", c.id, c.name, bad)
		}
	}
}

func TestRepoValueNameProblemSaysWhy(t *testing.T) {
	for name, want := range map[string]string{
		"STRIPE_SECRET_KEY": "",
		"NODE_AUTH_TOKEN":   "",
		"database_url":      "",
		"9LIVES":            "a variable's name is letters, digits and _, not starting with a digit",
		"PATH":              "PATH is reserved: abox and the agents' tools rely on it",
		"GH_ENTERPRISE":     "GH_ENTERPRISE is reserved: abox and the agents' tools rely on it",
		"https_proxy":       "https_proxy is reserved: the secrets proxy sets it",
		"Ssl_Cert_File":     "Ssl_Cert_File is reserved: the secrets proxy sets it",
	} {
		if got := RepoValueNameProblem(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestSecretHosts(t *testing.T) {
	for host, ok := range map[string]bool{
		"api.stripe.com": true, "*.algolia.net": true, "slack.com": true, "a-b.example.co.uk": true,
		"localhost": false, "API.stripe.com": false, "127.0.0.1": false, "*.com": false, "api.*.com": false, "-a.com": false,
		"a..com": false, "": false, "https://api.stripe.com": false, "api.stripe.com.": false, "*": false,
	} {
		if got := SecretHostProblem(host) == ""; got != ok {
			t.Errorf("%q: %v (%s)", host, got, SecretHostProblem(host))
		}
	}
}

// A newly bound host may not be a wildcard over a public suffix; one recorded earlier is still read.
func TestANewWildcardOverAPublicSuffixIsRefused(t *testing.T) {
	for host, ok := range map[string]bool{
		"*.co.uk": false, "*.vercel.app": false, "*.github.io": false, "*.amazonaws.com": false, "*.com": false,
		"*.algolia.net": true, "*.example.co.uk": true, "app.vercel.app": true, "api.stripe.com": true,
	} {
		if got := NewHostProblem(host) == ""; got != ok {
			t.Errorf("%q: %v (%s)", host, got, NewHostProblem(host))
		}
	}
	for _, host := range []string{"nas.local", "db.lan", "*.corp.internal", "x.home.arpa", "app.localhost"} {
		if p := NewHostProblem(host); !strings.Contains(p, "is on this box or its local network, which the secrets proxy does not reach") {
			t.Errorf("%s: %q", host, p)
		}
	}
	if p := NewHostProblem("*.vercel.app"); p != `"*.vercel.app" covers every site under the public suffix vercel.app, which anyone can own: bind the exact host names` {
		t.Errorf("%s", p)
	}
	if SecretHostProblem("*.vercel.app") != "" || !WildcardOverPublicSuffix("*.vercel.app") || WildcardOverPublicSuffix("vercel.app") {
		t.Error("a recorded binding over a public suffix must still read")
	}
	for _, s := range SecretServices() {
		for _, h := range s.Hosts {
			if WildcardOverPublicSuffix(h) {
				t.Errorf("the catalog binds %s", h)
			}
		}
	}
}

func TestValueRules(t *testing.T) {
	for v, want := range map[string]string{
		"sk_test_abc":             "",
		"":                        "the value is empty",
		"has space":               "",
		" lead":                   "the value starts or ends with a space",
		"a\tb":                    "the value holds a control character (a secret is one line of text)",
		"two\nlines":              "the value holds a control character (a secret is one line of text)",
		strings.Repeat("x", 9000): "the value is longer than 8192 bytes",
	} {
		if got := secret.LineProblem([]byte(v), MaxSecretValue); got != want {
			t.Errorf("secret %q: %q, want %q", v[:min(len(v), 12)], got, want)
		}
	}
	for v, want := range map[string]string{
		"acct_123":                "",
		"a value with spaces":     "",
		"naïve":                   "",
		`say "hi"`:                `a plain value may not hold ', " or \ (its line in the environment file would change it)`,
		strings.Repeat("x", 5000): "the value is longer than 4096 bytes",
		"#comment":                "a plain value may not start with # or ;",
	} {
		if got := PlainValueProblem(v); got != want {
			t.Errorf("plain %q: %q, want %q", v[:min(len(v), 12)], got, want)
		}
	}
}

func TestTheEnvironmentFileRoundTrips(t *testing.T) {
	file := FormatEnvFile(map[string]string{"B": "two words", "A": "sk_test_ABOXPHxyz"})
	if string(file) != "# abox: this repository's values (abox secret list); a secret's line holds its placeholder, never its value\nA=sk_test_ABOXPHxyz\nB=two words\n" {
		t.Errorf("%q", file)
	}
	got := ParseEnvFile(append(file, []byte("\n# a comment\nnot a line\nC=\n")...))
	if len(got) != 3 || got["A"] != "sk_test_ABOXPHxyz" || got["B"] != "two words" || got["C"] != "" {
		t.Errorf("%v", got)
	}
	if p := RepoEnvFile(Paths{Etc: "/etc/abox"}, "acme/web"); p != "/etc/abox/repo-env/acme__web.env" {
		t.Errorf("%s", p)
	}
}

func TestPlaceholdersAreTheServicesShapeAndRandom(t *testing.T) {
	a, err := NewPlaceholder("sk_test_", rand.Reader)
	b, _ := NewPlaceholder("sk_test_", rand.Reader)
	if err != nil || a == b || !regexp.MustCompile(`^sk_test_ABOXPH[0-9A-Za-z]{32}$`).MatchString(a) {
		t.Errorf("%v %q %q", err, a, b)
	}
	if p, _ := NewPlaceholder("", rand.Reader); len(p) != 38 || secret.LineProblem([]byte(p), MaxSecretValue) != "" || PlainValueProblem(p) != "" {
		t.Errorf("%q", p)
	}
}
