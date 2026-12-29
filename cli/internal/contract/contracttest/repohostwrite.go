package contracttest

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
)

// FakeCredentialAsk is one POST /repo/credential the fake answered (never its password).
type FakeCredentialAsk struct {
	Slug, Use string
	Renew     bool
}

// FakeChange is one POST /changes the fake answered, and the URL it gave.
type FakeChange struct{ Slug, Head, Base, Title, Body, URL string }

// FakePassword is the password POST /repo/credential answers when RepoHostFake.Password is empty.
const FakePassword = "fake-host-token-0123456789"

// post serves the two write operations only the git gateway asks (sys.RepoHost's Credential and OpenChange).
func (f *RepoHostFake) post(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/repo/credential" && r.URL.Path != "/changes" {
		f.refuse(w, http.StatusNotFound, "POST "+r.URL.Path+" is not an operation of repo-host@1 this fake serves")
		return
	}
	if e, ok := f.Errors[r.URL.Path]; ok {
		fail(w, e)
		return
	}
	var in struct {
		Slug  string `json:"slug"`
		Use   string `json:"use"`
		Renew bool   `json:"renew"`
		Head  string `json:"head"`
		Base  string `json:"base"`
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if json.Unmarshal(data, &in) != nil || in.Slug == "" {
		f.refuse(w, http.StatusUnprocessableEntity, "slug is required")
		return
	}
	if e, ok := f.SlugErrors[in.Slug]; ok {
		fail(w, e)
		return
	}
	if !slices.ContainsFunc(f.Repos, func(repo FakeRepo) bool { return repo.Slug == in.Slug }) {
		f.refuse(w, http.StatusForbidden, "repository "+in.Slug+" not found")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/repo/credential":
		if in.Use != "fetch" && in.Use != "push" {
			f.refuse(w, http.StatusUnprocessableEntity, "use is fetch or push")
			return
		}
		f.credentials = append(f.credentials, FakeCredentialAsk{Slug: in.Slug, Use: in.Use, Renew: in.Renew})
		password := f.Password
		if password == "" {
			password = FakePassword
		}
		if in.Renew && f.RenewPassword != "" {
			password = f.RenewPassword
		}
		answer(w, map[string]any{"username": "x-access-token", "password": password, "expires_at": nil})
	case "/changes":
		if in.Head == "" || in.Base == "" || in.Title == "" {
			f.refuse(w, http.StatusUnprocessableEntity, "head, base and title are required")
			return
		}
		url := "https://forge.example/" + in.Slug + "/pull/" + strconv.Itoa(len(f.changes)+1)
		f.changes = append(f.changes, FakeChange{Slug: in.Slug, Head: in.Head, Base: in.Base, Title: in.Title, Body: in.Body, URL: url})
		answer(w, map[string]any{"id": in.Slug + "#" + strconv.Itoa(len(f.changes)), "url": url, "state": "open", "head": in.Head})
	}
}

// CredentialAsks: each credential asked, in order.
func (f *RepoHostFake) CredentialAsks() []FakeCredentialAsk {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeCredentialAsk(nil), f.credentials...)
}

// Changes: each draft change opened, in order.
func (f *RepoHostFake) Changes() []FakeChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeChange(nil), f.changes...)
}

// openChanges: GET /changes' answer, the drafts the fake opened in slug (all open), those of head alone when given.
func (f *RepoHostFake) openChanges(slug, head string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []map[string]any{}
	for i, c := range f.changes {
		if c.Slug == slug && (head == "" || c.Head == head) {
			out = append(out, map[string]any{"id": c.Slug + "#" + strconv.Itoa(i+1), "url": c.URL, "state": "open", "head": c.Head})
		}
	}
	return out
}
