package sys

import (
	"bytes"
	"errors"

	"github.com/taseenb/abox/cli/internal/secret"
)

const credentialLimit = 64 << 10

// ReadCredential reads a credential systemd decrypted into a unit's $CREDENTIALS_DIRECTORY, every CR and LF removed.
func ReadCredential(files FS, path string) (secret.Secret, error) {
	data, err := files.ReadFile(path)
	if err != nil {
		return secret.Secret{}, err
	}
	defer secret.Wipe(data)
	if len(data) > credentialLimit {
		return secret.Secret{}, errors.New("the credential is larger than any token, key or password")
	}
	clean := make([]byte, 0, len(data))
	for _, b := range data {
		if b != '\r' && b != '\n' {
			clean = append(clean, b)
		}
	}
	s := secret.New(clean)
	secret.Wipe(clean)
	return s, nil
}

func ReadCredentialText(files FS, path string) (secret.Secret, error) {
	data, err := files.ReadFile(path)
	if err != nil {
		return secret.Secret{}, err
	}
	defer secret.Wipe(data)
	return secret.FromReader(bytes.NewReader(data), credentialLimit)
}
