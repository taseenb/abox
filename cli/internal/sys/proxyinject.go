package sys

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/secret"
)

type Injection struct {
	Placeholder string
	Value       secret.Secret
}

// InjectHeaders replaces each injection's placeholder with its value in each credential header (box.CredentialHeader);
// an `Authorization: Basic` credential is decoded, replaced and encoded again. A placeholder in any other header stays:
// a host that echoes a header must not hand the value back.
func InjectHeaders(h http.Header, inj []Injection) []int {
	used := make([]bool, len(inj))
	for name, values := range h {
		if !box.CredentialHeader(name) {
			continue
		}
		for i, v := range values {
			values[i] = replaceAll(v, inj, used)
			if http.CanonicalHeaderKey(name) == "Authorization" {
				values[i] = replaceBasic(values[i], inj, used)
			}
		}
	}
	var out []int
	for i, u := range used {
		if u {
			out = append(out, i)
		}
	}
	return out
}

func replaceAll(v string, inj []Injection, used []bool) string {
	for i, x := range inj {
		if x.Placeholder != "" && strings.Contains(v, x.Placeholder) {
			v = strings.ReplaceAll(v, x.Placeholder, string(x.Value.Reveal()))
			used[i] = true
		}
	}
	return v
}

func replaceBasic(v string, inj []Injection, used []bool) string {
	scheme, cred, ok := strings.Cut(v, " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return v
	}
	plain, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cred))
	if err != nil {
		return v
	}
	defer secret.Wipe(plain)
	changed := false
	for i, x := range inj {
		if x.Placeholder != "" && bytes.Contains(plain, []byte(x.Placeholder)) {
			plain = bytes.ReplaceAll(plain, []byte(x.Placeholder), x.Value.Reveal())
			used[i], changed = true, true
		}
	}
	if !changed {
		return v
	}
	return scheme + " " + base64.StdEncoding.EncodeToString(plain)
}

func ScrubHeaders(h http.Header, inj []Injection) {
	for _, values := range h {
		for i, v := range values {
			for _, x := range inj {
				if value := x.Value.Reveal(); x.Placeholder != "" && len(value) > 0 && strings.Contains(v, string(value)) {
					v = strings.ReplaceAll(v, string(value), x.Placeholder)
				}
			}
			values[i] = v
		}
	}
}
