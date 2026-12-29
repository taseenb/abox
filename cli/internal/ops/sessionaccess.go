package ops

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/taseenb/abox/cli/internal/apply"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// The push's preflight (all or nothing): every member with work is asked before any git change, and one
// that cannot be pushed (or, with pr, cannot open changes) refuses the whole push.

// NothingPushed starts the refusal of a push whose preflight failed; a line per member follows.
const NothingPushed = "nothing was pushed."

// Doctor hints: as root on the box (the client rewrites `sudo abox`), and for the person's account in a session.
const (
	doctorAsRoot   = "Run sudo abox doctor to see why."
	doctorFromHome = "From your computer, run abox doctor to see why."
)

// preflight asks the access of each member that will push or open a draft; nil when every one can.
func (r sessionRig) preflight(ctx context.Context, works []*memberWork, pr bool) error {
	if r.Access == nil {
		return nil
	}
	var lines []string
	for _, w := range works {
		if w == nil || !w.work && !(pr && w.draftable()) {
			continue
		}
		if why, _ := r.Access(ctx, w.repo, pr); why != "" {
			lines = append(lines, w.repo+": "+why)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return &Error{Kind: KindRefused, Detail: NothingPushed + "\n" + strings.Join(lines, "\n")}
}

// boxAccess is the root's preflight: the repo host's access read, or repo's can_push from a host without it.
func boxAccess(d Deps) func(ctx context.Context, slug string, change bool) (string, bool) {
	return func(ctx context.Context, slug string, change bool) (string, bool) {
		h, err := sys.RepoHostOf(d.S.FS, d.P.Root)
		if errors.Is(err, sys.ErrNoRepoHost) {
			return apply.NoRepoHost(d.S.FS, d.P, " to ask") + ".", false
		}
		if err != nil {
			return "The box has no repo host to ask. " + doctorAsRoot, false
		}
		title := apply.HostTitle(d.S.FS, d.P, h.Provider)
		a, err := h.Access(ctx, slug, change)
		if errors.Is(err, sys.ErrNoAccessRead) {
			a, err = canPushOf(ctx, h, slug, change)
		}
		return accessReason(title, slug, a, err, change, doctorAsRoot, nowOf(d.S.Now)), err == nil
	}
}

// boxTitle is the repo host's name (the manifest's), else "the repo host".
func boxTitle(d Deps) func() string {
	return func() string {
		h, err := sys.RepoHostOf(d.S.FS, d.P.Root)
		if err != nil {
			return apply.HostTitle(d.S.FS, d.P, "")
		}
		return apply.HostTitle(d.S.FS, d.P, h.Provider)
	}
}

// canPushOf answers as the gateway does for a host without the access read: repo's can_push, change not checked.
func canPushOf(ctx context.Context, h *sys.RepoHost, slug string, change bool) (sys.RepoAccess, error) {
	st, err := h.Repo(ctx, slug)
	if err != nil {
		return sys.RepoAccess{}, err
	}
	a := sys.RepoAccess{Push: sys.AccessVerdict{OK: st.CanPush}}
	if change && st.CanPush {
		a.Change = &sys.AccessVerdict{OK: true, Why: "not checked"}
	}
	return a, nil
}

// accessReason is why slug cannot be pushed ("" when it can), with the fix this release has: the host's why (the
// App's install link, a token's settings), the rate limit's end, the doctor for a refused credential. The credential is
// named in the provider's words (sys.CredentialSubject), as repos add's refusal names it.
func accessReason(title, slug string, a sys.RepoAccess, err error, change bool, doctor string, now time.Time) string {
	var e *sys.RepoHostError
	switch {
	case errors.Is(err, box.ErrGatewayNoAnswer):
		return capitalized(err.Error())
	case errors.Is(err, box.ErrGatewayNoRepo):
		return slug + " is not one of the box's repositories. From your computer, run abox repos add " + slug + "."
	case errors.As(err, &e) && e.Kind == "auth":
		return capitalized(title) + " refused the box's credential. " + doctor
	case errors.As(err, &e) && e.Kind == "rate" && e.RetryAfter > 0:
		return capitalized(title) + "'s rate limit for the box's credential ends at " + now.Add(e.RetryAfter).Format("15:04") +
			". Run abox push again then."
	case errors.As(err, &e) && e.Kind == "refused":
		return capitalized(title) + " refused " + slug + " (" + sys.RepoHostWords(err) + ")."
	case err != nil:
		return capitalized(title) + " could not tell whether the box can push to " + slug + " (" +
			strings.TrimSuffix(sys.RepoHostWords(err), ".") + "). Run abox push again in a minute."
	case !a.Push.OK:
		return because(sys.CredentialSubject(a.Credential)+" cannot push to "+slug+".", a.Push.Why)
	case change && a.Change != nil && !a.Change.OK:
		return because(sys.CredentialSubject(a.Credential)+" cannot open changes on "+slug+".", a.Change.Why)
	}
	return ""
}

// because is what, then the host's why as its own sentence (only why when it already says what).
func because(what, why string) string {
	why = strings.TrimSpace(why)
	switch {
	case why == "":
		return what
	case strings.Contains(why, "cannot push") || strings.Contains(why, "cannot open"):
		return strings.TrimSuffix(why, ".") + "."
	}
	return what + " " + strings.TrimSuffix(why, ".") + "."
}

func capitalized(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func nowOf(now func() time.Time) time.Time {
	if now == nil {
		return time.Now()
	}
	return now()
}
