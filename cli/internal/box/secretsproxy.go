package box

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/secret"
)

// The secrets proxy: one unit under a dynamic user, on 127.0.0.1 only, that puts each secret's value into the request
// headers of its bound hosts in place of its placeholder. Installed with the first secret, removed with the last.
const (
	SecretsProxyPort = 49382
	SecretsProxyUnit = "abox-secrets-proxy.service"
	// SecretsProxySocketUnit holds the proxy's port (SecretsProxyAddr) for SecretsProxyUnit, as GatewaySocketUnit does.
	SecretsProxySocketUnit = "abox-secrets-proxy.socket"
	SecretsCAKey           = "secrets_ca_key"
	// SecretsProxyUIDsEnv carries the agents' uid and the person's into the unit: the only accounts the proxy serves.
	SecretsProxyUIDsEnv = "ABOX_SECRETS_PROXY_UIDS"
	// ProxyRequestsName is the file of the proxy's runtime directory (/run/abox-secrets-proxy) with the counts of its requests.
	ProxyRequestsName   = "requests.json"
	ProxyBindingsSchema = "abox/proxy-bindings@1"
	SystemCABundle      = "/etc/ssl/certs/ca-certificates.crt"
	proxyCAValidity     = 365 * 24 * time.Hour
	proxyCARenewal      = 30 * 24 * time.Hour
)

func ProxyDir(p Paths) string { return filepath.Join(p.Etc, "proxy") }

func ProxyCAFile(p Paths) string { return filepath.Join(ProxyDir(p), "ca.crt") }

func ProxyBundleFile(p Paths) string { return filepath.Join(ProxyDir(p), "ca-bundle.pem") }

func ProxyBindingsFile(p Paths) string { return filepath.Join(ProxyDir(p), "bindings.json") }

func ProxyEnvFile(p Paths) string { return filepath.Join(ProxyDir(p), "env") }

func SecretsProxyAddr() string { return "127.0.0.1:" + strconv.Itoa(SecretsProxyPort) }

func ProxyURL() string { return "http://" + SecretsProxyAddr() }

func ProxyEnv(p Paths) []byte {
	ca, bundle := ProxyCAFile(p), ProxyBundleFile(p)
	lines := []string{
		"# abox: the secrets proxy's environment; no value is secret",
		"HTTPS_PROXY=" + ProxyURL(), "https_proxy=" + ProxyURL(),
		"HTTP_PROXY=" + ProxyURL(), "http_proxy=" + ProxyURL(),
		"NO_PROXY=localhost,127.0.0.1,::1", "no_proxy=localhost,127.0.0.1,::1",
		"NODE_EXTRA_CA_CERTS=" + ca, "NODE_USE_ENV_PROXY=1",
		"SSL_CERT_FILE=" + bundle, "REQUESTS_CA_BUNDLE=" + bundle, "CURL_CA_BUNDLE=" + bundle,
		"GIT_SSL_CAINFO=" + bundle, "PIP_CERT=" + bundle,
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

type ProxyBinding struct {
	Repo        string   `json:"repo"`
	Name        string   `json:"name"`
	Credential  string   `json:"credential"`
	Placeholder string   `json:"placeholder"`
	Hosts       []string `json:"hosts"`
}

type ProxyBindings struct {
	Schema   string         `json:"schema"`
	Bindings []ProxyBinding `json:"bindings"`
}

func BindingsOf(recs []RepoSecret) ProxyBindings {
	out := ProxyBindings{Schema: ProxyBindingsSchema, Bindings: []ProxyBinding{}}
	for _, r := range recs {
		if r.Class == ClassSecret && r.Credential != "" && r.Placeholder != "" && len(r.Hosts) > 0 {
			out.Bindings = append(out.Bindings, ProxyBinding{Repo: r.Repo, Name: r.Name, Credential: r.Credential,
				Placeholder: r.Placeholder, Hosts: append([]string(nil), r.Hosts...)})
		}
	}
	sort.Slice(out.Bindings, func(i, j int) bool {
		a, b := out.Bindings[i], out.Bindings[j]
		return a.Repo < b.Repo || a.Repo == b.Repo && a.Name < b.Name
	})
	return out
}

func (b ProxyBindings) Format() []byte {
	data, _ := json.MarshalIndent(b, "", "  ")
	return append(data, '\n')
}

var (
	repoSecretCredentialName = regexp.MustCompile(`^secret_[0-9a-f]{16}$`)
	placeholderText          = regexp.MustCompile(`^[!-~]{16,}$`)
)

func ParseBindings(data []byte) (ProxyBindings, error) {
	var b ProxyBindings
	if err := json.Unmarshal(data, &b); err != nil {
		return ProxyBindings{}, fmt.Errorf("the bindings do not parse: %w", err)
	}
	if b.Schema != ProxyBindingsSchema {
		return ProxyBindings{}, fmt.Errorf("the bindings' schema is %q, not %s", b.Schema, ProxyBindingsSchema)
	}
	seen := map[string]bool{}
	for _, x := range b.Bindings {
		switch {
		case !repoSecretCredentialName.MatchString(x.Credential):
			return ProxyBindings{}, fmt.Errorf("%s/%s: %q is not a repository secret's credential", x.Repo, x.Name, x.Credential)
		case !placeholderText.MatchString(x.Placeholder) || !strings.Contains(x.Placeholder, "ABOXPH"):
			return ProxyBindings{}, fmt.Errorf("%s/%s: the placeholder is not one abox makes", x.Repo, x.Name)
		case seen[x.Placeholder]:
			return ProxyBindings{}, fmt.Errorf("%s/%s: the placeholder is another secret's too", x.Repo, x.Name)
		case len(x.Hosts) == 0:
			return ProxyBindings{}, fmt.Errorf("%s/%s: no host", x.Repo, x.Name)
		}
		seen[x.Placeholder] = true
		for _, h := range x.Hosts {
			if p := SecretHostProblem(h); p != "" {
				return ProxyBindings{}, fmt.Errorf("%s/%s: %s", x.Repo, x.Name, p)
			}
		}
	}
	return b, nil
}

func (b ProxyBindings) For(host string) []ProxyBinding {
	var out []ProxyBinding
	for _, x := range b.Bindings {
		if slices.ContainsFunc(x.Hosts, func(h string) bool { return HostMatches(h, host) }) {
			out = append(out, x)
		}
	}
	return out
}

// HostMatches: the same name, or for `*.example.com` any name under example.com (not example.com itself).
func HostMatches(pattern, host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		return len(host) > len(rest)+1 && strings.HasSuffix(host, "."+rest)
	}
	return host == pattern
}

func BoundHosts(recs []RepoSecret) []string {
	var out []string
	for _, x := range BindingsOf(recs).Bindings {
		out = append(out, x.Hosts...)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// PermittedDomains are the CA's name constraints: a host, or for `*.example.com` example.com (every name under it).
func PermittedDomains(hosts []string) []string {
	var out []string
	for _, h := range hosts {
		out = append(out, strings.TrimPrefix(h, "*."))
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// SecretsProxyCredentialLines: LoadCredentialEncrypted= lines for sealed files only (systemd refuses a missing one).
func SecretsProxyCredentialLines(recs []RepoSecret, credstore string, sealed func(name string) bool) string {
	names := []string{SecretsCAKey}
	for _, x := range BindingsOf(recs).Bindings {
		names = append(names, x.Credential)
	}
	var lines []string
	for _, n := range names {
		if sealed(n) {
			lines = append(lines, "LoadCredentialEncrypted="+n+":"+credstore+"/"+CredentialFile(n))
		}
	}
	return strings.Join(lines, "\n")
}

// NewProxyCA makes the box CA for hosts: a P-256 key and a certificate whose critical name constraints permit those
// hosts' names only and no address, so its key cannot sign for any other site.
func NewProxyCA(hosts []string, now time.Time, rnd io.Reader) ([]byte, secret.Secret, error) {
	domains := PermittedDomains(hosts)
	if len(domains) == 0 {
		return nil, secret.Secret{}, errors.New("a CA with no bound host would be unconstrained")
	}
	key, keyPEM, err := secret.GenerateECKey(rnd)
	if err != nil {
		return nil, secret.Secret{}, err
	}
	defer key.Destroy()
	serial, err := randomSerial(rnd)
	if err != nil {
		return nil, secret.Secret{}, err
	}
	_, all4, _ := net.ParseCIDR("0.0.0.0/0")
	_, all6, _ := net.ParseCIDR("::/0")
	tmpl := &x509.Certificate{
		SerialNumber:                serial,
		Subject:                     pkix.Name{CommonName: "abox secrets proxy CA", Organization: []string{"abox"}},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(proxyCAValidity),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         domains,
		ExcludedIPRanges:            []*net.IPNet{all4, all6},
	}
	der, err := x509.CreateCertificate(rnd, tmpl, tmpl, key.Public(), key)
	if err != nil {
		keyPEM.Destroy()
		return nil, secret.Secret{}, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyPEM, nil
}

func randomSerial(rnd io.Reader) (*big.Int, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(rnd, b); err != nil {
		return nil, err
	}
	b[0] &= 0x7f
	return new(big.Int).SetBytes(b), nil
}

func ParseProxyCA(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("no PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

func ProxyCACurrent(certPEM []byte, hosts []string, now time.Time) bool {
	cert, err := ParseProxyCA(certPEM)
	if err != nil || !cert.IsCA || !cert.PermittedDNSDomainsCritical {
		return false
	}
	have := append([]string(nil), cert.PermittedDNSDomains...)
	sort.Strings(have)
	return slices.Equal(have, PermittedDomains(hosts)) && cert.NotAfter.After(now.Add(proxyCARenewal))
}

// ProxyBundle is the system's bundle, then the box CA; the doctor compares the deployed one with it.
func ProxyBundle(system, ca []byte) []byte {
	out := append([]byte{}, system...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, ca...)
}
