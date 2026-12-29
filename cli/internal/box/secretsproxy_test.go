package box

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/testkey"
)

var proxyRecs = []RepoSecret{
	{Repo: "acme/web", Name: "STRIPE_SECRET_KEY", Class: ClassSecret, Credential: RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY"),
		Placeholder: testkey.Of("placeholder", "0123456789abcdefghijABCDEFGHIJ01"), Hosts: []string{"api.stripe.com"}},
	{Repo: "acme/web", Name: "APP_MODE", Class: ClassPlain},
	{Repo: "acme/api", Name: "ALGOLIA_API_KEY", Class: ClassSecret, Credential: RepoSecretCredential("acme/api", "ALGOLIA_API_KEY"),
		Placeholder: "ABOXPH0123456789abcdefghijABCDEFGHIJ02", Hosts: []string{"*.algolia.net", "api.stripe.com"}},
}

func TestTheBindingsAreTheSecretsWithoutTheirValues(t *testing.T) {
	b := BindingsOf(proxyRecs)
	if len(b.Bindings) != 2 || b.Bindings[0].Repo != "acme/api" || b.Bindings[1].Name != "STRIPE_SECRET_KEY" {
		t.Fatalf("%+v", b)
	}
	back, err := ParseBindings(b.Format())
	if err != nil || len(back.Bindings) != 2 {
		t.Fatalf("%v %+v", err, back)
	}
	if got := back.For("API.Stripe.com."); len(got) != 2 {
		t.Errorf("api.stripe.com: %+v", got)
	}
	if got := back.For("xyz-dsn.algolia.net"); len(got) != 1 || got[0].Name != "ALGOLIA_API_KEY" {
		t.Errorf("algolia: %+v", got)
	}
	for _, none := range []string{"algolia.net", "evil.com", "api.stripe.com.evil.com", "xapi.stripe.com"} {
		if got := back.For(none); len(got) != 0 {
			t.Errorf("%s: %+v", none, got)
		}
	}
	if hosts := BoundHosts(proxyRecs); strings.Join(hosts, " ") != "*.algolia.net api.stripe.com" {
		t.Errorf("%v", hosts)
	}
	if d := PermittedDomains(BoundHosts(proxyRecs)); strings.Join(d, " ") != "algolia.net api.stripe.com" {
		t.Errorf("%v", d)
	}
	sealed := testkey.Of("credential", strings.Repeat("ab", 8))
	for _, bad := range []string{
		`{"schema":"abox/proxy-bindings@0","bindings":[]}`,
		`{"schema":"abox/proxy-bindings@1","bindings":[{"repo":"a/b","name":"K","credential":"gh_token","placeholder":"ABOXPH0123456789abcdef","hosts":["a.example.com"]}]}`,
		`{"schema":"abox/proxy-bindings@1","bindings":[{"repo":"a/b","name":"K","credential":"` + sealed + `","placeholder":"short","hosts":["a.example.com"]}]}`,
		`{"schema":"abox/proxy-bindings@1","bindings":[{"repo":"a/b","name":"K","credential":"` + sealed + `","placeholder":"ABOXPH0123456789abcdef","hosts":["127.0.0.1"]}]}`,
		`{"schema":"abox/proxy-bindings@1","bindings":[{"repo":"a/b","name":"K","credential":"` + sealed + `","placeholder":"ABOXPH0123456789abcdef","hosts":[]}]}`,
	} {
		if _, err := ParseBindings([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestTheProxyUnitLoadsOnlyTheSealedCredentials(t *testing.T) {
	stripe := RepoSecretCredential("acme/web", "STRIPE_SECRET_KEY")
	sealed := func(name string) bool { return name == SecretsCAKey || name == stripe }
	got := SecretsProxyCredentialLines(proxyRecs, "/etc/credstore.encrypted", sealed)
	want := "LoadCredentialEncrypted=secrets_ca_key:/etc/credstore.encrypted/abox-secrets-ca-key.cred\n" +
		"LoadCredentialEncrypted=" + stripe + ":/etc/credstore.encrypted/" + CredentialFile(stripe)
	if got != want {
		t.Errorf("%s", got)
	}
}

func TestTheProxyEnvironment(t *testing.T) {
	p, err := PathsFromEnv(func(string) string { return "" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	env := string(ProxyEnv(p))
	for _, want := range []string{"\nHTTPS_PROXY=http://127.0.0.1:49382\n", "\nhttps_proxy=http://127.0.0.1:49382\n", "\nno_proxy=localhost,127.0.0.1,::1\n",
		"\nNODE_EXTRA_CA_CERTS=/etc/abox/proxy/ca.crt\n", "\nNODE_USE_ENV_PROXY=1\n", "\nSSL_CERT_FILE=/etc/abox/proxy/ca-bundle.pem\n",
		"\nPIP_CERT=/etc/abox/proxy/ca-bundle.pem\n", "\nGIT_SSL_CAINFO=/etc/abox/proxy/ca-bundle.pem\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("no %q in\n%s", want, env)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(env), "\n")[1:] {
		name, _, _ := strings.Cut(line, "=")
		if RepoValueNameProblem(name) == "" {
			t.Errorf("a repository value may set %s", name)
		}
	}
}

// The CA's key signs for the bound hosts' names only: another site, or an address, does not verify.
func TestTheBoxCAIsConstrainedToTheBoundHosts(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	hosts := BoundHosts(proxyRecs)
	certPEM, keyPEM, err := NewProxyCA(hosts, now, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := ParseProxyCA(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(certPEM), "PRIVATE") || !strings.HasPrefix(string(keyPEM.Reveal()), "-----BEGIN "+"PRIVATE KEY-----") {
		t.Fatal("the certificate holds the key, or the key is not PEM")
	}
	key, err := secret.ParseECKey(keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	leaf := func(dns string, ip net.IP) *x509.Certificate {
		lk, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: dns}, NotBefore: now.Add(-time.Minute),
			NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		if dns != "" {
			tmpl.DNSNames = []string{dns}
		}
		if ip != nil {
			tmpl.IPAddresses = []net.IP{ip}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &lk.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := x509.ParseCertificate(der)
		return c
	}
	verify := func(c *x509.Certificate, name string) error {
		_, err := c.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, CurrentTime: now})
		return err
	}
	if err := verify(leaf("api.stripe.com", nil), "api.stripe.com"); err != nil {
		t.Errorf("a bound host: %v", err)
	}
	if err := verify(leaf("xyz-dsn.algolia.net", nil), "xyz-dsn.algolia.net"); err != nil {
		t.Errorf("a name under a wildcard: %v", err)
	}
	if err := verify(leaf("github.com", nil), "github.com"); err == nil {
		t.Error("the CA signed for github.com")
	}
	if err := verify(leaf("", net.ParseIP("140.82.112.3")), "140.82.112.3"); err == nil {
		t.Error("the CA signed for an address")
	}
	if !ProxyCACurrent(certPEM, hosts, now) || ProxyCACurrent(certPEM, hosts[:1], now) || ProxyCACurrent(certPEM, hosts, now.Add(340*24*time.Hour)) {
		t.Error("ProxyCACurrent")
	}
	if _, _, err := NewProxyCA(nil, now, rand.Reader); err == nil {
		t.Error("an unconstrained CA")
	}
}
