package ext

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// A record owns the namespace folders it recorded and its units name (an own-account service's RuntimeDirectory=);
// with no list, every folder present.
func TestTheNamespaceFoldersARecordOwns(t *testing.T) {
	units := map[string]string{
		"abox-hello.service":     "[Service]\nUser=hello\nRuntimeDirectory=hello hello-x\nCacheDirectory=hello\nStateDirectory=other\n",
		"abox-hello-tick.timer":  "[Timer]\nOnCalendar=daily\n",
		"abox-hello-logs.socket": "[Socket]\nListenStream=/run/hello/s\n",
	}
	text := func(u string) string { return units[u] }
	if got := UnitFolders("hello", units["abox-hello.service"]); !slices.Equal(got, []string{"/run/hello", "/var/cache/hello"}) {
		t.Errorf("UnitFolders: %q", got)
	}
	present := []string{"/run/hello", "/var/lib/hello", "/var/cache/hello", "/var/log/hello"}
	rec := namespaced(nil, []string{"/var/lib/hello"}, "abox-hello.service", "abox-hello-tick.timer")
	own := FoldersOwned("hello", rec, present, text)
	if !slices.Equal(own, []string{"/var/lib/hello", "/run/hello", "/var/cache/hello"}) {
		t.Errorf("owned: %q", own)
	}
	problems := FolderProblems("hello", present, own)
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "/var/log/hello is not a folder hello made") {
		t.Errorf("problems: %q", problems)
	}
	if got := FoldersOwned("hello", nil, present, text); got != nil {
		t.Errorf("no record: %q", got)
	}
	fsys := fstest.MapFS{"r/run/hello": {}, "r/var/log/hello": {}, "r/var/lib/hello-x": {}}
	lstat := func(p string) (fs.FileInfo, error) { return fsys.Stat(strings.TrimPrefix(p, "/")) }
	if got := PresentFolders(lstat, "/r", "hello"); !slices.Equal(got, []string{"/run/hello", "/var/log/hello"}) {
		t.Errorf("present: %q", got)
	}
}
