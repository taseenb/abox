package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The person's own push (InSession) cannot run sudo: a gateway that does not answer names their computer's doctor;
// root's path keeps its sudo hint (the client rewrites it). A refusal's "abox: " (git's remote: lines) is left out.
func TestTheCallersHintsFitWhoRunsIt(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for _, c := range []struct {
		inSession bool
		want      string
	}{
		{true, "the gateway does not answer. From your computer, run abox doctor to see why."},
		{false, "the gateway does not answer. Run sudo abox doctor to see why"},
	} {
		_, err := Caller{Base: gone.URL, User: "abox-dev", InSession: c.inSession}.Draft(context.Background(), DraftRequest{Slug: "acme/web"})
		if err == nil || err.Error() != c.want {
			t.Errorf("in session %v: %v", c.inSession, err)
		}
	}
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, notServed("acme/x"), http.StatusNotFound)
	}))
	defer refusing.Close()
	_, err := Caller{Base: refusing.URL, InSession: true}.Draft(context.Background(), DraftRequest{Slug: "acme/x"})
	if want := "the gateway refused the draft: acme/x is not one of the box's repositories. From your computer, run abox repos add acme/x."; err == nil || err.Error() != want {
		t.Errorf("a refused draft: %v", err)
	}
}
