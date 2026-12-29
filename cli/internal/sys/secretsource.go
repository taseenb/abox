package sys

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/taseenb/abox/cli/internal/secret"
)

const secretFileLimit = 1 << 20

// SecretSource is `--secret-file PATH|-`: read once into memory, never copied to disk or logged; path and hash stay.
type SecretSource struct {
	Path    string
	hash    string
	content secret.Secret
}

func LoadSecretSource(files FS, stdin io.Reader, path string) (*SecretSource, error) {
	s := &SecretSource{Path: path}
	if path == "-" {
		content, err := secret.FromReader(stdin, secretFileLimit)
		if err != nil {
			return nil, fmt.Errorf("could not read the secrets on standard input: %w", err)
		}
		s.content = content
		return s, nil
	}
	data, err := files.ReadFileLimit(path, secretFileLimit)
	if errors.Is(err, ErrTooLarge) {
		return nil, fmt.Errorf("secret file is too large to be a list of credentials: %s", path)
	}
	if err != nil {
		return nil, fmt.Errorf("secret file is not readable: %s", path)
	}
	defer secret.Wipe(data)
	sum := sha256.Sum256(data)
	s.hash = hex.EncodeToString(sum[:])
	s.content = secret.New(data)
	return s, nil
}

func (s *SecretSource) Loaded() bool { return s != nil && s.content.Len() > 0 }

func (s *SecretSource) Lookup(name string) (secret.Secret, bool) {
	if s == nil {
		return secret.Secret{}, false
	}
	for _, line := range bytes.Split(s.content.Reveal(), []byte("\n")) {
		if trimmed := bytes.TrimLeft(line, " \t\r\v\f"); len(trimmed) > 0 && trimmed[0] == '#' {
			continue
		}
		key, value, found := bytes.Cut(line, []byte("="))
		if !found || string(bytes.Trim(key, " \t\r\v\f")) != name {
			continue
		}
		return secret.New(bytes.TrimSuffix(value, []byte("\r"))), true
	}
	return secret.Secret{}, false
}

func (s *SecretSource) Reader() io.Reader { return s.content.Reader() }

func (s *SecretSource) Forget() {
	if s != nil {
		s.content.Destroy()
		s.content = secret.Secret{}
	}
}

func (s *SecretSource) Hash() string {
	if s == nil {
		return ""
	}
	return s.hash
}

// Standard input never counts as edited.
func (s *SecretSource) EditedSince(then string) bool {
	if s == nil || s.Path == "" || s.Path == "-" {
		return false
	}
	return s.hash != then
}

func SecretValue(name string, value secret.Secret) *SecretSource {
	return &SecretSource{content: secret.Join(name+"=", value)}
}
