package sys

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"

	"github.com/taseenb/abox/cli/internal/secret"
)

// PlainText is the value of a setting the admin declared not secret: the one place a repository value leaves its type.
func PlainText(s secret.Secret) string { return string(s.Reveal()) }

func ValueLines(names []string, values []secret.Secret) secret.Secret {
	var b bytes.Buffer
	for i, n := range names {
		b.WriteString(n + "=")
		b.Write(values[i].Reveal())
		b.WriteByte('\n')
	}
	s := secret.New(b.Bytes())
	secret.Wipe(b.Bytes())
	return s
}

type DotenvEntry struct {
	Name        string
	Line        int
	Value       secret.Secret
	Problem     string
	LooksSecret bool
}

const dotenvLimit = 1 << 20

var (
	dotenvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	// a password in a URL, with or without a user (`redis://:pw@host` too)
	urlPassword = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://[^/:@\s]*:[^/@\s]+@`)
)

func ReadDotenv(files FS, path string) ([]DotenvEntry, error) {
	data, err := files.ReadFileLimit(path, dotenvLimit)
	if err != nil {
		if err == ErrTooLarge {
			return nil, fmt.Errorf("%s is larger than %d bytes: not a dotenv file", path, dotenvLimit)
		}
		return nil, fmt.Errorf("could not read %s: %w", path, err)
	}
	defer secret.Wipe(data)
	return ParseDotenv(data), nil
}

// ParseDotenvText parses a dotenv secret; digest is HMAC-SHA256 under key of prefix, "\n", text. It parses a copy
// (ParseDotenv wipes each value in place).
func ParseDotenvText(prefix string, text secret.Secret, key []byte) (entries []DotenvEntry, digest string) {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(prefix + "\n"))
	h.Write(text.Reveal())
	data := append([]byte(nil), text.Reveal()...)
	defer secret.Wipe(data)
	return ParseDotenv(data), hex.EncodeToString(h.Sum(nil))
}

// ParseDotenv reads `NAME=value` lines as dotenv tools do; a multi-line value is an entry with a problem.
func ParseDotenv(data []byte) []DotenvEntry {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := bytes.Split(data, []byte("\n"))
	var out []DotenvEntry
	for i := 0; i < len(lines); i++ {
		n := i + 1
		line := bytes.TrimSpace(bytes.TrimSuffix(lines[i], []byte("\r")))
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		line = bytes.TrimPrefix(line, []byte("export "))
		key, rest, ok := bytes.Cut(line, []byte("="))
		name := string(bytes.TrimSpace(key))
		if !ok || !dotenvName.MatchString(name) {
			out = append(out, DotenvEntry{Line: n, Problem: "not a NAME=value line"})
			continue
		}
		rest = bytes.TrimLeft(rest, " \t")
		e := DotenvEntry{Name: name, Line: n}
		var value []byte
		if len(rest) > 0 && (rest[0] == '"' || rest[0] == '\'') {
			q := rest[0]
			v, closed, after := quoted(rest[1:], q)
			for !closed && i+1 < len(lines) {
				i++
				_, closed, _ = quoted(lines[i], q)
				e.Problem = "its value spans several lines (a repository value is one line)"
			}
			switch {
			case !closed:
				e.Problem = "its quote is not closed"
			case e.Problem == "" && len(bytes.TrimSpace(after)) > 0 && bytes.TrimSpace(after)[0] != '#':
				e.Problem = "text follows its closing quote"
			case e.Problem == "" && bytes.ContainsAny(v, "\n\r"):
				e.Problem = "its value spans several lines (a repository value is one line)"
			}
			value = v
		} else {
			if j := bytes.Index(rest, []byte(" #")); j >= 0 {
				rest = rest[:j]
			}
			value = bytes.TrimRight(rest, " \t")
		}
		if e.Problem == "" {
			e.Value = secret.New(value)
			e.LooksSecret = looksSecret(value)
		}
		secret.Wipe(value)
		out = append(out, e)
	}
	return out
}

func quoted(s []byte, q byte) (value []byte, closed bool, after []byte) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == q:
			return value, true, s[i+1:]
		case q == '"' && c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				value = append(value, '\n')
			case 'r':
				value = append(value, '\r')
			case 't':
				value = append(value, '\t')
			default:
				value = append(value, s[i])
			}
		default:
			value = append(value, c)
		}
	}
	return value, false, nil
}

func looksSecret(value []byte) bool {
	return secret.HasSecret(string(value)) || urlPassword.Match(value)
}
