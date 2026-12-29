package box

import (
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
)

// Each entry is usable as it stands: valid hosts and names, no name in two services.
func TestTheSecretsCatalogIsValid(t *testing.T) {
	seen := map[string]string{}
	if len(SecretServices()) < 16 {
		t.Fatalf("%d services", len(SecretServices()))
	}
	for _, s := range SecretServices() {
		if s.ID == "" || s.Name == "" || s.Header == "" || len(s.Hosts) == 0 || len(s.Names) == 0 {
			t.Errorf("%+v: incomplete", s)
		}
		for _, h := range s.Hosts {
			if p := SecretHostProblem(h); p != "" {
				t.Errorf("%s: %s", s.ID, p)
			}
		}
		for _, n := range append(append([]string(nil), s.Names...), s.Plain...) {
			if p := RepoValueNameProblem(n); p != "" {
				t.Errorf("%s: %s", s.ID, p)
			}
			if other, ok := seen[n]; ok {
				t.Errorf("%s is %s's and %s's", n, other, s.ID)
			}
			seen[n] = s.ID
		}
		if len(s.Prefix) > 12 || secret.LineProblem([]byte(s.Prefix+"x"), MaxSecretValue) != "" {
			t.Errorf("%s: prefix %q", s.ID, s.Prefix)
		}
	}
	if s, ok := SecretServiceFor("STRIPE_SECRET_KEY"); !ok || s.Hosts[0] != "api.stripe.com" || s.Prefix != "sk_test_" {
		t.Errorf("%+v", s)
	}
	if s, ok := PlainServiceFor("TWILIO_ACCOUNT_SID"); !ok || s.ID != "twilio" {
		t.Errorf("%+v", s)
	}
	if _, ok := SecretServiceFor("MY_OWN_KEY"); ok {
		t.Error("an unknown name was found")
	}
}
