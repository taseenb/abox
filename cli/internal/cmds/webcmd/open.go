package webcmd

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/flow"
)

// --open PATH: the login link's fragment carries to=PATH, and the web opens it after the login. Only four pages,
// checked here and again by the web with the same rule (web/src/lib/open-to.ts): a task's page (/tasks/KEY, the start
// comment's follow command), an extension's op form with its args filled
// (/config/extensions?op=ID.NAME&ID.NAME.ARG=VALUE…), an extension's page (/settings/x/ID),
// and the list of boxes (/config/boxes).

var (
	openID   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	openName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// openTaskKey: the task's key as one segment encoded as a URI component (encodeURIComponent's characters and %XX):
	// no raw "/", "?" or "#"
	openTaskKey = regexp.MustCompile(`^(?:[A-Za-z0-9\-_.!~*'()]|%[0-9A-Fa-f]{2})+$`)
)

const openMax = 2048

var errOpen = errors.New("not a page --open takes")

// checkOpen: p is one of the pages --open takes, else a usage error naming them.
func checkOpen(p string) error {
	if err := openPage(p); err != nil {
		return flow.Usagef("--open takes a task's page (/tasks/KEY), an extension's op form (/config/extensions?op=ID.NAME), its page (/settings/x/ID) or the list of boxes (/config/boxes), not %q", p)
	}
	return nil
}

func openPage(p string) error {
	if len(p) > openMax || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return errOpen
	}
	if key, ok := strings.CutPrefix(p, "/tasks/"); ok {
		return openTask(key)
	}
	if p == managePath {
		return nil
	}
	u, err := url.Parse(p)
	switch {
	case err != nil:
		return errOpen
	case u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || u.RawPath != "" || u.ForceQuery:
		return errOpen
	}
	if id, ok := strings.CutPrefix(u.Path, "/settings/x/"); ok {
		if u.RawQuery != "" || !openID.MatchString(id) {
			return errOpen
		}
		return nil
	}
	if u.Path != "/config/extensions" {
		return errOpen
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["op"]) != 1 {
		return errOpen
	}
	op := q.Get("op")
	id, name, _ := strings.Cut(op, ".")
	if !openID.MatchString(id) || !openName.MatchString(name) {
		return errOpen
	}
	for k, v := range q {
		arg, ok := strings.CutPrefix(k, op+".")
		if k != "op" && (!ok || !openName.MatchString(arg) || len(v) != 1) {
			return errOpen
		}
	}
	return nil
}

// openTask: the task page's key, one encoded segment (the only page with a RawPath) that decodes to SOURCE:THREAD, each
// part non-empty, valid UTF-8 and no control character.
func openTask(encoded string) error {
	if !openTaskKey.MatchString(encoded) {
		return errOpen
	}
	key, err := url.PathUnescape(encoded)
	if err != nil || !utf8.ValidString(key) || strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return errOpen
	}
	if colon := strings.IndexByte(key, ':'); colon < 1 || colon == len(key)-1 {
		return errOpen
	}
	return nil
}

// toPart: the fragment's to=PATH (encoded as a URI component: the web decodes it with decodeURIComponent); "" for none.
func toPart(p string) string {
	if p == "" {
		return ""
	}
	return "&to=" + strings.ReplaceAll(url.QueryEscape(p), "+", "%20")
}
