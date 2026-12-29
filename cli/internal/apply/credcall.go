package apply

import (
	"context"

	"github.com/taseenb/abox/cli/internal/sys"
)

// CredCall is what the installer's credential operations run with (life.Credentials via creds.Installer): signal
// context, session, binary, catalog cache key and initial models. Here because both sides import apply.
type CredCall struct {
	Ctx                  context.Context
	S                    sys.Session
	Exe                  string
	CatalogKey           string
	SeedModel, SeedSmall string
	// Exts: the extensions that the install adds, each with its resolved options (Seal tests their credentials with them)
	Exts map[string]map[string]any
}

// AcquireOptions: no prompt; Given are the credentials the installer just sealed (recorded, not said again).
type AcquireOptions struct {
	NonInteractive bool
	Given          []string
	// Beside: the admin's configuration, once the install added its harnesses to it: only the keys of those beside the
	// default are asked for ("": the default's and the extensions')
	Beside string
}
