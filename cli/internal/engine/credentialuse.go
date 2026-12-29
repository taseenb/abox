package engine

import (
	"cmp"
	"maps"
	"slices"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// CredentialUse: an installed extension's credential as abox auth shows it.
type CredentialUse struct {
	Owner   string // the extension that declares it
	NotUsed string // the options that leave it unused ("auth app"), "" when it is used
	Seal    string // the command that seals it: sudo abox auth set NAME, or its set_by op's
}

// CredentialUses maps each installed extension's declared credential to its use under cfg's options.
func CredentialUses(files sys.FS, p box.Paths, cfg *box.Config) (map[string]CredentialUse, error) {
	declared, err := CredentialManifests(files, p)
	out := map[string]CredentialUse{}
	for name, m := range declared {
		out[name] = CredentialUse{Owner: m.ID, NotUsed: m.NotUsed(name, ext.ConfiguredOptions(m, cfg)),
			Seal: "sudo abox " + m.SealCommand(name)}
	}
	return out, err
}

// SetByRefusal: abox auth set's refusal for name, a credential its extension's op tests and seals; nil for any other.
func SetByRefusal(files sys.FS, p box.Paths, name string) error {
	declared, err := CredentialManifests(files, p)
	if err != nil || declared[name] == nil {
		return err
	}
	return declared[name].SetByRefusal(name)
}

// NotConnected: the command that connects extension id (its manifest's SetupCommand, else the seal command of a credential
// it uses) when the credentials its options use are sealed by its own ops (set_by) and none of them is sealed: such an
// extension is not connected yet, which is not a refusal. "" otherwise, or when it uses no such credential.
func NotConnected(files sys.FS, p box.Paths, cfg *box.Config, id string) string {
	declared, _ := CredentialManifests(files, p)
	store := &sys.Credstore{FS: files, Paths: p}
	seal, setup := "", ""
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		m := declared[name]
		if m.ID != id || m.NotUsed(name, ext.ConfiguredOptions(m, cfg)) != "" {
			continue
		}
		if m.Credentials[name].SetBy == "" || store.Has(name) {
			return ""
		}
		seal, setup = cmp.Or(seal, "sudo abox "+m.SealCommand(name)), m.SetupCommand()
	}
	if c := setup; c != "" && seal != "" {
		return "sudo abox " + c
	}
	return seal
}
