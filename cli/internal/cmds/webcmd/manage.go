package webcmd

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"time"

	"github.com/taseenb/abox/cli/internal/remote"
)

// The switch service's part for Configuration › Boxes. `/boxes/<token>/<from>` checks the boxes again and goes back to
// from's page. `/remove/<token>/<from>/<box>` and `/purge/<token>/<from>/<box>` ask the person first, on a page of this
// service: a GET shows the question and changes nothing, and only that page's own form can POST. A box's page is on
// another port, so it can open the question but never answer it.

const (
	managePath = "/config/boxes"
	askTTL     = 5 * time.Minute
)

// question is the one that the person has open: its nonce answers it once, for this verb and box only.
type question struct {
	nonce, verb, from, box string
	until                  time.Time
}

var askPage = template.Must(template.New("ask").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Title}} · abox</title>
<style nonce="{{.Nonce}}">
:root{color-scheme:light dark}
body{font:15px/1.5 ui-monospace,Menlo,Consolas,monospace;max-width:34rem;margin:15vh auto;padding:0 1.25rem;background:Canvas;color:CanvasText}
h1{font-size:1.15rem;margin:0 0 .75rem}p{margin:0 0 1rem}
label{display:flex;gap:.6rem;align-items:baseline;margin:0 0 1.5rem}
button,a{font:inherit;display:inline-block;padding:.45rem .9rem;border:1px solid CanvasText;border-radius:.4rem}
button{background:CanvasText;color:Canvas;cursor:pointer;margin-right:.5rem}a{color:CanvasText;text-decoration:none}
</style></head><body><main><h1>{{.Title}}</h1>
{{if eq .Verb "remove"}}<p>{{.Box}} leaves the list on this computer. The box itself does not change. To list it again, run <b>abox add {{.Box}} {{.Dest}}</b>.</p>
{{else}}<p>This computer deletes what it keeps for {{.Box}}: its configuration and skills as they were last synced, what it knows of your sessions' preferences, and the sudo password if it remembers one. The box itself does not change, nor do your own files in <b>~/.abox</b>.</p>
{{end}}<form method="post"><input type="hidden" name="nonce" value="{{.Nonce}}">
{{if and (eq .Verb "remove") .Kept}}<label><input type="checkbox" name="purge" value="yes"><span>Also delete the data that this computer keeps for it</span></label>
{{end}}<button>{{.Button}}</button><a href="{{.Back}}">Cancel</a></form></main></body></html>
`))

// manage answers the three verbs; the caller checked the host, the token and that a person follows a link.
func (s *switcher) manage(rw http.ResponseWriter, req *http.Request, verb, from, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ports, known := s.pages[from]
	if s.closed || !known {
		plain(rw, http.StatusNotFound, "not found")
		return
	}
	if err := s.w.client.Resolver().Reload(); err != nil {
		plain(rw, http.StatusBadGateway, err.Error())
		return
	}
	box, unlisted := s.w.client.Box(name)
	switch {
	case verb == "boxes":
		s.back(rw, from, ports)
	case verb == "remove" && name == from:
		plain(rw, http.StatusConflict, fmt.Sprintf("this is the page of %s. Remove it from another box's page, or run abox remove %s", name, name))
	case verb == "remove" && unlisted != nil, verb == "purge" && req.Method == http.MethodGet && !slices.Contains(remote.Kept(s.e.Session), name):
		s.back(rw, from, ports) // done already, in another tab or terminal: the page shows how things are
	case req.Method == http.MethodGet:
		s.askPerson(rw, verb, from, box, name, ports)
	default:
		s.answer(rw, req, verb, from, name, ports)
	}
}

// back sends the browser to from's page with the boxes as they are now, and no login: the page still has its own.
func (s *switcher) back(rw http.ResponseWriter, from string, ports remote.Ports) {
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	around := s.w.lookAround(ctx, s.e, from)
	rw.Header().Del("Content-Type")
	rw.Header().Set("Location", remote.BaseURL(ports.Local)+"#"+s.w.fragment(from, ports.Local, s, around)+toPart(managePath))
	rw.WriteHeader(http.StatusSeeOther)
}

func (s *switcher) askPerson(rw http.ResponseWriter, verb, from string, box remote.Box, name string, ports remote.Ports) {
	raw := make([]byte, switchTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		plain(rw, http.StatusInternalServerError, err.Error())
		return
	}
	s.asked = &question{nonce: base64.RawURLEncoding.EncodeToString(raw), verb: verb, from: from, box: name, until: s.e.Now().Add(askTTL)}
	base := remote.BaseURL(ports.Local)
	h := rw.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// With no-referrer, a browser sends the form's Origin as null. The form's answer goes on to the box's page, and a
	// browser checks form-action for that too.
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; style-src 'nonce-%s'; form-action 'self' %s; frame-ancestors 'none'; base-uri 'none'", s.asked.nonce, base))
	title, button := "Remove "+name+" from the list?", "Remove"
	if verb == "purge" {
		title, button = "Delete the data kept for "+name+"?", "Delete the data"
	}
	_ = askPage.Execute(rw, map[string]any{
		"Title": title, "Button": button, "Verb": verb, "Box": name, "Dest": box.Dest, "Nonce": s.asked.nonce,
		"Kept": slices.Contains(remote.Kept(s.e.Session), name), "Back": base + managePath[1:],
	})
}

func (s *switcher) answer(rw http.ResponseWriter, req *http.Request, verb, from, name string, ports remote.Ports) {
	req.Body = http.MaxBytesReader(rw, req.Body, 1024)
	if req.Header.Get("Origin") != fmt.Sprintf("http://127.0.0.1:%d", s.port) || req.Header.Get("Sec-Fetch-Site") != "same-origin" || req.ParseForm() != nil {
		plain(rw, http.StatusForbidden, "only this page's own form")
		return
	}
	q := s.asked
	if q == nil || subtle.ConstantTimeCompare([]byte(req.PostForm.Get("nonce")), []byte(q.nonce)) != 1 ||
		q.verb != verb || q.from != from || q.box != name || s.e.Now().After(q.until) {
		plain(rw, http.StatusConflict, "this question is no longer open. Go back to the box's page and ask again")
		return
	}
	s.asked = nil
	if verb == "remove" {
		if err := s.w.client.Remove(name); err != nil {
			plain(rw, http.StatusBadGateway, err.Error())
			return
		}
		s.closeOf(name)
		fmt.Fprintf(s.e.Err, "the page removed %s from this machine's registry. The box itself is not changed\n", name)
	}
	if verb == "purge" || req.PostForm.Get("purge") == "yes" {
		if _, err := s.w.client.PurgeKept(s.e.Session, name); err != nil {
			plain(rw, http.StatusBadGateway, fmt.Sprintf("the data kept for %s was not deleted: %v", name, err))
			return
		}
		fmt.Fprintf(s.e.Err, "the page deleted what this machine kept for %s\n", name)
	}
	s.back(rw, from, ports)
}

// closeOf closes the tunnel to a box that left the list, when this command opened it.
func (s *switcher) closeOf(name string) {
	delete(s.open, name)
	delete(s.pages, name)
	s.opened = slices.DeleteFunc(s.opened, func(box remote.Box) bool {
		if box.Name != name {
			return false
		}
		s.closeTunnel(s.ctx, box)
		return true
	})
}

func plain(rw http.ResponseWriter, status int, msg string) {
	rw.WriteHeader(status)
	_, _ = fmt.Fprintln(rw, msg)
}
