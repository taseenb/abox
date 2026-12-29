package box

import (
	"strings"

	"github.com/taseenb/abox/cli/internal/secret"
)

// A credential-shaped value, or a secret bound to the repo host's domain, is accepted with a warning.

// CredentialShaped: value (trimmed) holds what the shared secret rules call a credential.
func CredentialShaped(value string) bool { return secret.HasSecret(strings.TrimSpace(value)) }

// WithinHost: host (a binding's, "*.NAME" for every name under NAME) is domain or a name under it.
func WithinHost(host, domain string) bool {
	if domain == "" {
		return false
	}
	name := strings.ToLower(strings.TrimPrefix(host, "*."))
	domain = strings.ToLower(domain)
	return name == domain || strings.HasSuffix(name, "."+domain)
}

func CredentialValueWarning(name, why string) string {
	return name + " " + why + ": the agents could act with it, which abox otherwise never lets them (they hold no credential). " +
		"If it is for a package registry, use a token that can only read packages (a fine-grained token with read access " +
		"to packages, nothing else)"
}
