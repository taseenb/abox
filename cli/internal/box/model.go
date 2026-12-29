package box

import (
	"encoding/json"
	"regexp"
	"strings"
)

// The names of a model's provider and of its credential, and what a unit sees of the credentials.

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// CredentialFile is a credential's sealed file name: forge_token's is abox-forge-token.cred.
func CredentialFile(name string) string {
	return "abox-" + strings.ReplaceAll(name, "_", "-") + ".cred"
}

// CredentialsWall: the lines that show a unit no credentials' folder but its own (own, its unit's name; "" none): an
// empty read-only tmpfs over root's /run/credentials, and own's folder bound back ("-": a unit that loads nothing has
// none). A folder another unit gets later lands under the tmpfs, never in sight (the ops' and hooks' /run is the same).
func CredentialsWall(root, own string) []string {
	out := []string{"TemporaryFileSystem=" + root + "/run/credentials:ro"}
	if own != "" {
		out = append(out, "BindReadOnlyPaths=-"+root+"/run/credentials/"+own)
	}
	return out
}

// DefaultProvider: the provider of the default harness's default model (the root harness, else the first harness under
// extensions, as HarnessIn reads it), "" none.
func DefaultProvider(config []byte) string {
	var c struct {
		Harness    any `json:"harness"`
		Extensions map[string]struct {
			Models struct {
				Default any `json:"default"`
			} `json:"models"`
		} `json:"extensions"`
	}
	if json.Unmarshal(config, &c) != nil {
		return ""
	}
	harness, _ := c.Harness.(string)
	if _, ok := c.Extensions[harness]; !ok || !IsHarness(harness) {
		harness = ""
		for _, id := range HarnessIDs() {
			if _, ok := c.Extensions[id]; ok {
				harness = id
				break
			}
		}
	}
	model, _ := c.Extensions[harness].Models.Default.(string)
	id, _, _ := strings.Cut(model, "/")
	return id
}

func ModelWarning(config []byte, hasCred func(name string) bool) string {
	if doc, err := ParseDoc(config); err == nil && HarnessIn(doc) == "" {
		// no harness, no place for a model: the harness's own warning says what to add first
		return ""
	}
	id := DefaultProvider(config)
	switch {
	case id == "":
		return "no model is configured, so nothing will start work. Set one with sudo abox model set default <provider/model>"
	case !providerID.MatchString(id):
		return ""
	}
	if hasCred("provider_" + id) {
		return ""
	}
	// the harness's own sign-in (its subscription provider) runs its models without a key
	if doc, err := ParseDoc(config); err == nil && ConfigFrom(doc).SignIn(id) {
		return ""
	}
	return "the default model's provider " + id + " has no key, so nothing will start work. Seal one with sudo abox provider login " + id
}
