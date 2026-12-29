package mask

import (
	"regexp"
	"strings"
)

var (
	// tokenLike: an sk- key, or a 24+ run of base64, base64url, hex or JWT characters holding a digit and a letter
	tokenLike = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}|[A-Za-z0-9+/=_.-]{24,}`)
	// tokenValue: the value after Bearer or a token key (token=, "accessToken": ...), whatever its length
	tokenValue = regexp.MustCompile(`(?i)(bearer\s+|token["']?\s*[=:]\s*)[^\s,}]+`)
	hasDigit   = regexp.MustCompile(`[0-9]`)
	hasLetter  = regexp.MustCompile(`[A-Za-z]`)
)

// Tokens hides what looks like a token: `harness status`'s masking and the host call's quoted stderr line.
func Tokens(s string) string {
	s = tokenValue.ReplaceAllString(s, "${1}"+Masked)
	return tokenLike.ReplaceAllStringFunc(s, func(run string) string {
		if strings.HasPrefix(run, "sk-") || hasDigit.MatchString(run) && hasLetter.MatchString(run) {
			return Masked
		}
		return run
	})
}
