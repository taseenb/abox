package box

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"slices"
	"strings"
)

// The gateway's secret has two copies: sealed for its unit, and in the person's ~/.git-credentials for git's store
// helper. Root keeps a fingerprint of it, so that both can be compared without decrypting the sealed one.

// GatewayCredentialsMax bounds the person's ~/.git-credentials as abox reads it.
const GatewayCredentialsMax = 1 << 20

// GatewayStoreLine is the gateway's line in the person's ~/.git-credentials, the one git's store helper reads for the
// gateway's address. It is written as git's store writes it (the port's colon as %3a), so the store's rewrite after
// each use keeps the line.
func GatewayStoreLine(user string, secret []byte) []byte {
	line := make([]byte, 0, len(user)+len(secret)+40)
	line = append(line, "http://"+user+":"...)
	line = append(line, secret...)
	return append(line, "@"+gatewayStoreHost()+"\n"...)
}

// gatewayStoreHost is the gateway's address as git's store writes it: the host, then the port after an encoded colon.
func gatewayStoreHost() string { return strings.Replace(GatewayAddr(), ":", "%3a", 1) }

// GatewaySecretIn answers the secret of user's gateway line in a ~/.git-credentials, wherever the line is among the
// person's other lines. The first such line counts, as git's store reads it. The address may also be written with a
// plain colon or %3A (a line written by hand).
func GatewaySecretIn(data []byte, user string) ([]byte, bool) {
	for _, line := range bytes.Split(data, []byte("\n")) {
		if secret, ok := gatewayLine(line, user); ok {
			return secret, secret != nil
		}
	}
	return nil, false
}

// GatewayStoreWith is the person's ~/.git-credentials (data) with user's gateway line holding secret. The first
// gateway line is replaced, or the line goes first when there is none (where git's store puts a new line). Every
// other line is kept byte for byte.
func GatewayStoreWith(data []byte, user string, secret []byte) []byte {
	line := GatewayStoreLine(user, secret)
	defer clear(line)
	for start := 0; start < len(data); {
		end, next := lineAt(data, start)
		if _, ok := gatewayLine(data[start:end], user); ok {
			return slices.Concat(data[:start], line, data[next:])
		}
		start = next
	}
	return slices.Concat(line, data)
}

// lineAt: the end of the line at start in data (before its newline), and where the next line starts.
func lineAt(data []byte, start int) (end, next int) {
	if i := bytes.IndexByte(data[start:], '\n'); i >= 0 {
		return start + i, start + i + 1
	}
	return len(data), len(data)
}

// gatewayLine: line (without its newline) is user's line for the gateway's address; its secret, nil when the secret
// is not one abox writes.
func gatewayLine(line []byte, user string) ([]byte, bool) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	prefix := []byte("http://" + user + ":")
	if !bytes.HasPrefix(line, prefix) {
		return nil, false
	}
	for _, host := range []string{gatewayStoreHost(), GatewayAddr(), strings.Replace(GatewayAddr(), ":", "%3A", 1)} {
		suffix := []byte("@" + host)
		if !bytes.HasSuffix(line, suffix) || len(line) < len(prefix)+len(suffix) {
			continue
		}
		secret := line[len(prefix) : len(line)-len(suffix)]
		if len(secret) == 0 || bytes.ContainsAny(secret, "@:/\r ") {
			return nil, true
		}
		return secret, true
	}
	return nil, false
}

// GatewayFingerprint is the fingerprint file's text for secret: its SHA-256 in hex and a newline.
func GatewayFingerprint(secret []byte) []byte {
	sum := sha256.Sum256(secret)
	return []byte(hex.EncodeToString(sum[:]) + "\n")
}

// GatewayFingerprintMatches tells whether fingerprint (the file's text) is secret's.
func GatewayFingerprintMatches(fingerprint, secret []byte) bool {
	return len(fingerprint) > 0 && subtle.ConstantTimeCompare(fingerprint, GatewayFingerprint(secret)) == 1
}
