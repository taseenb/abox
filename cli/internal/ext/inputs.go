package ext

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// A started unit's inputs besides its text; a difference restarts it (a re-sealed credential, a new release).

// UnitInputs: "sha256:" of the unit's text, the digest and each LoadCredentialEncrypted= file's ciphertext (missing
// counts as absent).
func UnitInputs(text, digest string, read func(path string) ([]byte, error)) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "unit %d\n%s\nextension %s\n", len(text), text, digest)
	for _, line := range strings.Split(text, "\n") {
		v, ok := strings.CutPrefix(line, "LoadCredentialEncrypted=")
		if !ok {
			continue
		}
		name, file, ok := strings.Cut(v, ":")
		if !ok {
			continue // systemd's own search: abox writes no such line
		}
		data, err := read(file)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(h, "credential %s absent\n", name)
		case err != nil:
			return "", fmt.Errorf("the credential %s: %w", name, err)
		default:
			sum := sha256.Sum256(data)
			fmt.Fprintf(h, "credential %s %x\n", name, sum)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// StartedInputs: UnitInputs of each of m's started system units.
func (m *Manifest) StartedInputs(units map[string]string, digest string, read func(path string) ([]byte, error)) (map[string]string, error) {
	out := map[string]string{}
	for _, u := range m.StartedUnits() {
		text, ok := units[u]
		if !ok {
			continue
		}
		in, err := UnitInputs(text, digest, read)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", u, err)
		}
		out[u] = in
	}
	return out, nil
}

// InputsChanged: the units whose inputs differ from the recorded, sorted. A unit with none recorded is not one: its
// text decides.
func InputsChanged(recorded, now map[string]string) []string {
	var out []string
	for _, u := range sortedKeys(now) {
		if was, ok := recorded[u]; ok && was != now[u] {
			out = append(out, u)
		}
	}
	return out
}
