package secret

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestECKeyGeneratesParsesAndSignsWithoutShowingItself(t *testing.T) {
	k, pemText, err := GenerateECKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(pemText.Reveal()), "-----BEGIN "+"PRIVATE KEY-----\n") {
		t.Fatal("not a PKCS #8 PEM block")
	}
	back, err := ParseECKey(pemText)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("data"))
	sig, err := back.Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil || !ecdsa.VerifyASN1(k.Public().(*ecdsa.PublicKey), sum[:], sig) {
		t.Fatalf("the parsed key does not sign as the generated one: %v", err)
	}
	var _ crypto.Signer = back
	for _, shown := range []string{fmt.Sprintf("%v %+v %#v %s %q", back, back, back, back, back), back.String()} {
		if strings.Contains(shown, "BEGIN") || strings.Count(shown, "[redacted]") < 1 {
			t.Errorf("shown as %q", shown)
		}
	}
	if _, err := json.Marshal(back); err == nil {
		t.Error("encoded")
	}
	back.Destroy()
	if _, err := back.Sign(rand.Reader, sum[:], crypto.SHA256); err == nil {
		t.Error("a destroyed key signed")
	}
	for _, bad := range []string{"", "nope", string(pemText.Reveal()) + "x", strings.Replace(string(pemText.Reveal()), "PRIVATE KEY", "RSA PRIVATE KEY", 2)} {
		if _, err := ParseECKey(FromString(bad)); err == nil {
			t.Errorf("parsed %d bytes of junk", len(bad))
		} else if strings.Contains(err.Error(), "MIG") {
			t.Error("the error quotes the input")
		}
	}
}
