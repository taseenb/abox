package life

import (
	"io"

	"github.com/taseenb/abox/cli/internal/apply"
)

// Credentials are the installer's in-process credential operations; a failure is apply.ErrSaid.
type Credentials interface {
	// Models checks the given default and small models, or asks for them, and returns the models chosen.
	Models(c apply.CredCall, model, small string, nonInteractive bool) (string, string, error)
	// Acquire records the credentials the last uninstall kept, seals the providers' keys and the harness server's
	// password.
	Acquire(c apply.CredCall, o apply.AcquireOptions) error
	// Seal seals the credential name (--credential's) with the value read from value.
	Seal(c apply.CredCall, name string, value io.Reader) error
	// Status prints the credentials' status.
	Status(c apply.CredCall) error
}
