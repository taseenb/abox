package diag

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/taseenb/abox/cli/internal/ext"
	"github.com/taseenb/abox/cli/internal/sys"
)

// SigninEnd: a harness's sign-in as its own file says it: State "until" (EndsAt ahead), "ended"
// (EndsAt past) or "none" (no file: the harness is not signed in). EndsAt: RFC 3339, UTC ("" for none).
type SigninEnd struct {
	State  string `json:"state"`
	EndsAt string `json:"ends_at,omitempty"`
}

// signinLimit: the most of a sign-in file read.
const signinLimit = 256 << 10

// signinOf: harness m's sign-in end, read by root through the agents' home (agentsHome, asked only when it reads; no
// link followed) from the file its manifest declares (subscription.signin); only the declared field is read and nothing
// of the file is kept. nil when not root, when the manifest declares no file, or when the file cannot tell (not JSON,
// the field missing or no number): the words stay the configuration's. A revoked sign-in shows in no file: abox WORD
// status asks the harness.
func signinOf(agentsHome func() string, root bool, m *ext.Manifest, now time.Time) *SigninEnd {
	prof := m.HarnessProfile()
	if !root || prof == nil || prof.Subscription == nil || prof.Subscription.Signin == nil {
		return nil
	}
	decl := prof.Subscription.Signin
	dir := agentsHome()
	home, err := sys.OpenHome(dir, -1, -1)
	if err != nil {
		return nil
	}
	defer func() { _ = home.Close() }()
	data, err := home.ReadRegularLimit(filepath.Join(dir, filepath.FromSlash(decl.File)), signinLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return &SigninEnd{State: "none"}
	}
	if err != nil {
		return nil
	}
	ends, ok := signinEndsAt(data, decl.EndsAt)
	if !ok {
		return nil
	}
	s := &SigninEnd{State: "until", EndsAt: ends.UTC().Format(time.RFC3339)}
	if !ends.After(now) {
		s.State = "ended"
	}
	return s
}

// signinEndsAt: the number at field (a dotted path of keys) in the JSON object data, as milliseconds since the epoch.
func signinEndsAt(data []byte, field string) (time.Time, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return time.Time{}, false
	}
	for _, key := range strings.Split(field, ".") {
		o, ok := v.(map[string]any)
		if !ok {
			return time.Time{}, false
		}
		v = o[key]
	}
	n, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	ms, err := n.Int64()
	if err != nil || ms <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(ms), true
}

// sessionNow: s's clock, else the system's.
func sessionNow(s sys.Session) time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// signinDate: an RFC 3339 end as the words show it (the UTC date); the text as it is when it is no time.
func signinDate(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return clean(at)
	}
	return t.UTC().Format("2006-01-02")
}
