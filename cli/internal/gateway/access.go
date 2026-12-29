package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/taseenb/abox/cli/internal/sys"
)

// AccessAnswer is GET /abox/access/OWNER/REPO's answer: the host's access read (repo-host@1 access) for the box's
// credential, or, from a host without it, repo's can_push (no login, no kind, no credential; change "not checked" when it
// can push). Credential is the provider's word for the credential (revision 2), which the session's refusal starts with.
type AccessAnswer struct {
	Push       sys.AccessVerdict  `json:"push"`
	Change     *sys.AccessVerdict `json:"change,omitempty"`
	Login      string             `json:"login,omitempty"`
	Kind       string             `json:"kind,omitempty"`
	Credential string             `json:"credential,omitempty"`
}

// AccessError is the access endpoint's answer when the host failed (502): the host's HostErrorBody as it read it.
// Kind is "auth", "rate", "transient" or "refused", or "" when the host did not answer as a provider.
type AccessError struct {
	Error      string `json:"error"`
	Kind       string `json:"kind,omitempty"`
	Hint       string `json:"hint,omitempty"`
	RetryAfter int    `json:"retry_after,omitempty"`
}

// access answers the box's access to the configured repository slug (OWNER/REPO), with change when ?change=1.
func (s *Server) access(w http.ResponseWriter, r *http.Request, rest string) {
	owner, repo, ok := strings.Cut(rest, "/")
	if !ok || !slugPart(owner) || !slugPart(repo) {
		http.NotFound(w, r)
		return
	}
	slug, found := s.configured(owner + "/" + repo)
	if !found {
		http.Error(w, notServed(owner+"/"+repo), http.StatusNotFound)
		return
	}
	change := r.URL.Query().Get("change") == "1"
	line := auditLine{Op: "access", Repository: slug, Change: change}
	answer, err := s.accessOf(r.Context(), slug, change)
	if err != nil {
		line.Outcome, line.Reason = "failed", sys.RepoHostWords(err)
		s.audit(line)
		s.logf("%s: the repository host failed. %s", slug, err)
		out := AccessError{Error: err.Error()}
		var e *sys.RepoHostError
		if errors.As(err, &e) {
			out.Kind, out.Hint, out.RetryAfter = e.Kind, e.Hint, int(e.RetryAfter.Seconds())
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	switch {
	case !answer.Push.OK:
		line.Outcome, line.Reason = "no-push", answer.Push.Why
	case answer.Change != nil && !answer.Change.OK:
		line.Outcome, line.Reason = "no-change", answer.Change.Why
	default:
		line.Outcome = "ok"
	}
	s.audit(line)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

// accessOf asks the host's access read; a host without it (ErrNoAccessRead) answers from repo's can_push.
func (s *Server) accessOf(ctx context.Context, slug string, change bool) (AccessAnswer, error) {
	a, err := s.cfg.Host.Access(ctx, slug, change)
	if err == nil {
		return AccessAnswer{Push: a.Push, Change: a.Change, Login: a.Login, Kind: a.Kind, Credential: a.Credential}, nil
	}
	if !errors.Is(err, sys.ErrNoAccessRead) {
		return AccessAnswer{}, err
	}
	st, err := s.cfg.Host.Repo(ctx, slug)
	if err != nil {
		return AccessAnswer{}, err
	}
	out := AccessAnswer{Push: sys.AccessVerdict{OK: st.CanPush}}
	if !st.CanPush {
		out.Push.Why = sys.CredentialSubject("") + " cannot push to " + slug + "."
	}
	if change {
		v := sys.AccessVerdict{OK: st.CanPush, Why: "not checked"}
		if !st.CanPush {
			v.Why = out.Push.Why
		}
		out.Change = &v
	}
	return out, nil
}

// slugPart: one part of a slug as the git routes take it.
func slugPart(p string) bool {
	return p != "" && p != "." && p != ".." && !strings.ContainsFunc(p, func(r rune) bool {
		return !(r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_.-", r)))
	})
}

// names: the host's title and its word for a change, each plain (letters, digits, spaces, '-' and '.'; at most 40
// bytes), else "the repo host" and "change".
func (s *Server) names(ctx context.Context) (title, change string) {
	if s.cfg.Names != nil {
		title, change = s.cfg.Names(ctx)
	}
	if !plainWord(title) {
		title = "the repo host"
	}
	if !plainWord(change) {
		change = "change"
	}
	return title, change
}

func plainWord(w string) bool {
	return w != "" && len(w) <= 40 && strings.TrimSpace(w) == w && !strings.ContainsFunc(w, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '.')
	})
}

// sentence: s with its first letter upper case (a host's title that starts a sentence).
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
