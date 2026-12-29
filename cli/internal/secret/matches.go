package secret

import "crypto/subtle"

// Matches: b is the secret's value, compared in constant time (a password checked against the secret, the git
// gateway's).
func (s Secret) Matches(b []byte) bool { return subtle.ConstantTimeCompare(s.Reveal(), b) == 1 }
