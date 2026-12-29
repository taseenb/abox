package box

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A secret is a sealed credential and a placeholder; plain values live in the environment file; repo_secrets has none.

const (
	ClassSecret = "secret"
	ClassPlain  = "plain"
)

const (
	MaxSecretValue = 8192
	MaxPlainValue  = 4096
)

type RepoSecret struct {
	Repo        string   `json:"repo"`
	Name        string   `json:"name"`
	Class       string   `json:"class"`
	Credential  string   `json:"credential,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// RepoSecretCredential is secret_ + 16 hex of sha256(slug + "\n" + name): lower case, within purge-retained's pattern.
func RepoSecretCredential(slug, name string) string {
	sum := sha256.Sum256([]byte(slug + "\n" + name))
	return "secret_" + hex.EncodeToString(sum[:])[:16]
}

func RepoEnvFile(p Paths, slug string) string {
	return filepath.Join(RepoEnvDir(p), strings.Replace(slug, "/", "__", 1)+".env")
}

func RepoEnvDir(p Paths) string { return filepath.Join(p.Etc, "repo-env") }

// SetRepoSecret records rec, replacing the record of its repository and name.
func (in *Instance) SetRepoSecret(rec RepoSecret) {
	if i := slices.IndexFunc(in.RepoSecrets, func(r RepoSecret) bool { return r.Repo == rec.Repo && r.Name == rec.Name }); i >= 0 {
		in.RepoSecrets[i] = rec
		return
	}
	in.RepoSecrets = append(in.RepoSecrets, rec)
}

func (in *Instance) RemoveRepoSecret(slug, name string) {
	in.RepoSecrets = slices.DeleteFunc(in.RepoSecrets, func(r RepoSecret) bool { return r.Repo == slug && r.Name == name })
}

const placeholderAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewPlaceholder is the service's prefix (so shape-checking libraries accept it), ABOXPH and 32 base62 characters.
func NewPlaceholder(prefix string, rnd io.Reader) (string, error) {
	var b strings.Builder
	b.WriteString(prefix + "ABOXPH")
	buf := make([]byte, 64)
	for n := 0; n < 32; {
		if _, err := io.ReadFull(rnd, buf); err != nil {
			return "", fmt.Errorf("could not make a placeholder: %w", err)
		}
		for _, c := range buf {
			// 248 = 4 × 62: a byte below it maps to the alphabet without a bias
			if c < 248 && n < 32 {
				b.WriteByte(placeholderAlphabet[int(c)%62])
				n++
			}
		}
	}
	return b.String(), nil
}

var (
	repoValueName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	repoReservedPrefix = regexp.MustCompile(`^(GIT_|GH_|GITHUB_|SSH_|DBUS_)`)
	repoReservedShell  = map[string]bool{"BASH_ENV": true, "ENV": true, "PROMPT_COMMAND": true, "DOCKER_HOST": true}
	proxyVariables     = map[string]bool{
		"HTTPS_PROXY": true, "HTTP_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true, "NODE_EXTRA_CA_CERTS": true,
		"NODE_USE_ENV_PROXY": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "REQUESTS_CA_BUNDLE": true,
		"CURL_CA_BUNDLE": true, "GIT_SSL_CAINFO": true, "PIP_CERT": true,
	}
)

func RepoValueNameProblem(name string) string {
	switch {
	case !repoValueName.MatchString(name):
		return "a variable's name is letters, digits and _, not starting with a digit"
	case proxyVariables[strings.ToUpper(name)]:
		return name + " is reserved: the secrets proxy sets it"
	case name == "NODE_AUTH_TOKEN":
		// npm's .npmrc reads it; it changes nothing in Node itself
		return ""
	case isReservedEnv(name) || repoReservedPrefix.MatchString(name) || repoReservedShell[name] ||
		RepoHostEnvReserved(name, RepoHostEnvPrefixes()) ||
		HarnessEnvReserved(name, "", HarnessEnvPrefixes(), HarnessEnvKeys()):
		return name + " is reserved: abox and the agents' tools rely on it"
	}
	return ""
}

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func SecretHostProblem(host string) string {
	name := strings.TrimPrefix(host, "*.")
	labels := strings.Split(name, ".")
	bad := len(host) > 253 || len(labels) < 2 || strings.Contains(name, "*")
	for _, l := range labels {
		bad = bad || !hostLabel.MatchString(l)
	}
	if !bad && strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		bad = true
	}
	if bad {
		return fmt.Sprintf("%q is not a host name (a lower-case DNS name such as api.stripe.com, or *.algolia.net)", host)
	}
	return ""
}

// NewHostProblem refuses a name of the box or of its local network, which the proxy does not reach, and a wildcard over a public suffix (`*.co.uk` reaches sites anyone can own); an older binding
// is not refused when read (the proxy would stop): the doctor warns.
func NewHostProblem(host string) string {
	if p := SecretHostProblem(host); p != "" {
		return p
	}
	if LocalHost(strings.TrimPrefix(host, "*.")) {
		return fmt.Sprintf("%q is on this box or its local network, which the secrets proxy does not reach: bind a host of the internet", host)
	}
	switch suffix, name := suffixUnder(host), strings.TrimPrefix(host, "*."); {
	case suffix == "":
	case suffix == name:
		return fmt.Sprintf("%q covers every site under the public suffix %s, which anyone can own: bind the exact host names", host, name)
	default:
		return fmt.Sprintf("%q covers every site under public suffixes such as %s, which anyone can own: bind the exact host names", host, suffix)
	}
	return ""
}

func WildcardOverPublicSuffix(host string) bool { return suffixUnder(host) != "" }

// PlainValueProblem: one line systemd, the runner and the harness's plugin all read the same: no quote or backslash.
func PlainValueProblem(value string) string {
	switch {
	case value == "":
		return ""
	case len(value) > MaxPlainValue:
		return fmt.Sprintf("the value is longer than %d bytes", MaxPlainValue)
	case strings.TrimSpace(value) != value:
		return "the value starts or ends with a space"
	}
	if !utf8.ValidString(value) {
		return "the value is not UTF-8 text"
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "the value holds a control character (a plain value is one line of text)"
		}
	}
	if strings.ContainsAny(value, `'"\`) {
		return `a plain value may not hold ', " or \ (its line in the environment file would change it)`
	}
	if strings.HasPrefix(value, "#") || strings.HasPrefix(value, ";") {
		return "a plain value may not start with # or ;"
	}
	return ""
}

const envFileHeader = "# abox: this repository's values (abox secret list); a secret's line holds its placeholder, never its value\n"

func FormatEnvFile(values map[string]string) []byte {
	names := make([]string, 0, len(values))
	for n := range values {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(envFileHeader)
	for _, n := range names {
		b.WriteString(n + "=" + values[n] + "\n")
	}
	return []byte(b.String())
}

func ParseEnvFile(data []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok || !repoValueName.MatchString(name) {
			continue
		}
		out[name] = value
	}
	return out
}
