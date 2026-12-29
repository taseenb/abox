package webcmd

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// A build without the page (no scripts/build.sh before `go build`) says how to get it, and never serves its README.
func TestThePageOfAllBoxesSaysWhenItIsNotBuilt(t *testing.T) {
	bare := fstest.MapFS{"allpage/README": {Data: []byte("readme")}}
	built := fstest.MapFS{"allpage/README": {Data: []byte("readme")}, "allpage/index.html": {Data: []byte("the page")}}
	for _, c := range []struct {
		page fstest.MapFS
		name string
		code int
		body string
	}{
		{bare, "index.html", 404, "Build it with scripts/build.sh"},
		{bare, "all.js", 404, "not found"},
		{built, "index.html", 200, "the page"},
		{built, "README", 404, "not found"},
	} {
		rec := httptest.NewRecorder()
		servesFile(rec, c.page, c.name)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s: %d %q", c.name, rec.Code, rec.Body.String())
		}
	}
}
