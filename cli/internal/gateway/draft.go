package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode"
)

// draftMax bounds a draft's request.
const draftMax = 256 << 10

// DraftRequest is POST /abox/draft's body: a draft change from the pushed branch Head of Slug.
type DraftRequest struct {
	Slug  string `json:"slug"`
	Head  string `json:"head"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// DraftAnswer is the draft endpoint's answer: the change's URL; Existing when the change was already open (the
// gateway asks the host for an open change of the head first and opens none then).
type DraftAnswer struct {
	URL      string `json:"url"`
	Existing bool   `json:"existing,omitempty"`
}

// draft opens a draft change through the host from a pushed branch into the default branch.
func (s *Server) draft(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, draftMax+1))
	if err != nil || len(data) > draftMax {
		http.Error(w, "the draft's request is too large", http.StatusRequestEntityTooLarge)
		return
	}
	var in DraftRequest
	if json.Unmarshal(data, &in) != nil {
		http.Error(w, "the draft's request is not JSON with slug, head, title and body", http.StatusBadRequest)
		return
	}
	slug, found := s.configured(in.Slug)
	if !found {
		http.Error(w, notServed(in.Slug), http.StatusNotFound)
		return
	}
	line := auditLine{Op: "draft", Repository: slug, Head: in.Head, Outcome: "refused"}
	refuse := func(status int, why string) {
		line.Reason = why
		s.audit(line)
		http.Error(w, why, status)
	}
	if !branchName(in.Head) {
		refuse(http.StatusBadRequest, "the draft's head "+quote(in.Head)+" is not a branch name")
		return
	}
	if strings.TrimSpace(in.Title) == "" {
		refuse(http.StatusBadRequest, "a draft needs a title")
		return
	}
	repo, err := s.cfg.Host.Repo(r.Context(), slug)
	if err == nil && repo.DefaultBranch == "" {
		refuse(http.StatusBadGateway, "the repository host names no default branch of "+slug)
		return
	}
	if err != nil {
		line.Outcome, line.Reason = "failed", "the default branch could not be read"
		s.audit(line)
		s.hostFailed(w, r, slug, err)
		return
	}
	if strings.EqualFold(in.Head, repo.DefaultBranch) {
		refuse(http.StatusForbidden, whyDefault+". A draft's head is a pushed branch")
		return
	}
	open, err := s.cfg.Host.OpenChangeFor(r.Context(), slug, in.Head)
	if err != nil {
		line.Outcome, line.Reason = "failed", "the open changes could not be read"
		s.audit(line)
		s.hostFailed(w, r, slug, err)
		return
	}
	if open != "" {
		line.Outcome, line.URL = "existing", open
		s.audit(line)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DraftAnswer{URL: open, Existing: true})
		return
	}
	url, err := s.cfg.Host.OpenChange(r.Context(), slug, in.Head, repo.DefaultBranch, in.Title, in.Body)
	if err != nil {
		line.Outcome, line.Reason = "failed", "the repository host refused the draft"
		s.audit(line)
		s.hostFailed(w, r, slug, err)
		return
	}
	line.Outcome, line.URL = "opened", url
	s.audit(line)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(DraftAnswer{URL: url})
}

// branchName: name is a branch git would take (refs/heads/NAME), never an option.
func branchName(name string) bool {
	if name == "" || len(name) > 255 || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") ||
		strings.HasPrefix(name, "refs/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") ||
		strings.HasSuffix(name, ".lock") || name == "@" {
		return false
	}
	for _, bad := range []string{"..", "@{", "//", "/."} {
		if strings.Contains(name, bad) {
			return false
		}
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune(`~^:?*[\`, r)
	})
}

func quote(s string) string {
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return `"` + strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s) + `"`
}
