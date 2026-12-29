package secret

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
)

// ECKey: an ECDSA P-256 key (the box CA's) that signs without leaving its type; prints "[redacted]", never encodes.
type ECKey struct {
	k *ecdsa.PrivateKey
}

var ErrNoECKey = errors.New("no P-256 private key in PEM form (PKCS #8)")

func GenerateECKey(rand io.Reader) (ECKey, Secret, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand)
	if err != nil {
		return ECKey{}, Secret{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return ECKey{}, Secret{}, err
	}
	defer Wipe(der)
	text := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	defer Wipe(text)
	return ECKey{k: k}, New(text), nil
}

// ParseECKey reads a PEM PKCS #8 P-256 key; anything but white space around it is refused; errors never quote it.
func ParseECKey(s Secret) (ECKey, error) {
	data := s.Reveal()
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return ECKey{}, ErrNoECKey
	}
	defer Wipe(block.Bytes)
	if len(trimSpace(rest)) != 0 || len(block.Headers) != 0 {
		return ECKey{}, ErrNoECKey
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return ECKey{}, ErrNoECKey
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || ek.Curve != elliptic.P256() {
		return ECKey{}, ErrNoECKey
	}
	return ECKey{k: ek}, nil
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n') {
		b = b[1:]
	}
	return b
}

func (k ECKey) IsEmpty() bool { return k.k == nil }

func (k ECKey) Public() crypto.PublicKey {
	if k.k == nil {
		return nil
	}
	return &k.k.PublicKey
}

func (k ECKey) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if k.k == nil || k.k.D == nil || k.k.D.Sign() == 0 {
		return nil, errors.New("no key to sign with")
	}
	return k.k.Sign(rand, digest, opts)
}

func (k ECKey) Destroy() {
	if k.k == nil || k.k.D == nil {
		return
	}
	words := k.k.D.Bits()
	for i := range words {
		words[i] = 0
	}
	k.k.D.SetInt64(0)
}

func (ECKey) String() string { return redacted }

func (ECKey) GoString() string { return redacted }

func (ECKey) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

func (ECKey) MarshalJSON() ([]byte, error) {
	return nil, errors.New("secret: refusing to encode a private key")
}

func (ECKey) MarshalText() ([]byte, error) {
	return nil, errors.New("secret: refusing to encode a private key")
}
