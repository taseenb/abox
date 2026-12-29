package systest

import (
	"errors"
	"io"
	"io/fs"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/sys"
)

// ErrReadOnly is what every write of a ReadOnly FS answers.
var ErrReadOnly = errors.New("read-only: nothing is changed (dry run)")

// ReadOnly is inner with every write refused (ErrReadOnly), so a dry-run test sees nothing asked for a change.
func ReadOnly(inner sys.FS) sys.FS { return readOnly{inner} }

type readOnly struct{ sys.FS }

func (readOnly) WriteFile(string, []byte, fs.FileMode) error             { return ErrReadOnly }
func (readOnly) WriteSecret(string, secret.Secret, fs.FileMode) error    { return ErrReadOnly }
func (readOnly) CreateFile(string, []byte, fs.FileMode) error            { return ErrReadOnly }
func (readOnly) EnsureDir(string, fs.FileMode) error                     { return ErrReadOnly }
func (readOnly) OwnDir(string, fs.FileMode, int, int) error              { return ErrReadOnly }
func (readOnly) Remove(string) error                                     { return ErrReadOnly }
func (readOnly) RemoveAll(string) error                                  { return ErrReadOnly }
func (readOnly) Rename(string, string) error                             { return ErrReadOnly }
func (readOnly) Chmod(string, fs.FileMode) error                         { return ErrReadOnly }
func (readOnly) MkdirTemp(string, string) (string, error)                { return "", ErrReadOnly }
func (readOnly) CreateTemp(string, string) (string, error)               { return "", ErrReadOnly }
func (readOnly) WriteFileAs(string, []byte, fs.FileMode, int, int) error { return ErrReadOnly }
func (readOnly) Lchown(string, int, int) error                           { return ErrReadOnly }
func (readOnly) Link(string, string) error                               { return ErrReadOnly }
func (readOnly) Symlink(string, string) error                            { return ErrReadOnly }
func (readOnly) CreateWriter(string, fs.FileMode) (io.WriteCloser, error) {
	return nil, ErrReadOnly
}
func (readOnly) AppendFile(string, []byte, fs.FileMode) (bool, error) { return false, ErrReadOnly }
