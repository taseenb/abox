package ext

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTheAccountsOfAnOutsideNamespace(t *testing.T) {
	files := map[string]string{
		"/r/etc/passwd": "root:x:0:0:root:/root:/bin/bash\nhello:x:120:120::/nonexistent:/usr/sbin/nologin\n" +
			"hello-db:x:121:121::/nonexistent:/usr/sbin/nologin\nhellothere:x:122:122::/:/bin/sh\nbroken:x\n",
		"/r/etc/group": "root:x:0:\nhello:x:120:\nhello-db:x:121:\nhello-ops:x:1001:\n",
	}
	read := func(path string) ([]byte, error) {
		if s, ok := files[path]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	}
	present := NamespaceAccounts(read, "/r", "hello")
	if want := []NamespaceAccount{{"hello", false, 120}, {"hello-db", false, 121}, {"hello", true, 120}, {"hello-db", true, 121},
		{"hello-ops", true, 1001}}; !slices.Equal(present, want) {
		t.Fatalf("the namespace: %+v", present)
	}
	if got := AccountNames(present); !slices.Equal(got, []string{"hello", "hello-db", "hello-ops"}) {
		t.Errorf("the names: %q", got)
	}
	if got := NamespaceAccounts(read, "/elsewhere", "hello"); got != nil {
		t.Errorf("no files: %+v", got)
	}

	for _, c := range []struct {
		name            string
		installed, kept *Installed
		own             []string
		problems        []string
	}{
		{"a new extension owns none", nil, nil, nil, []string{
			"hello is an account of this box (uid 120) that hello did not make",
			"hello-db is an account of this box (uid 121) that hello did not make",
			"hello is a group of this box (gid 120) that hello did not make",
			"hello-db is a group of this box (gid 121) that hello did not make",
			"hello-ops is a person's group or root's on this box (gid 1001)"}},
		{"its record's", namespaced([]string{"hello", "hello-db"}, nil), nil, []string{"hello", "hello-db"}, []string{
			"hello-ops is a person's group or root's on this box (gid 1001)"}},
		{"a kept record's (a removal that kept its data)", nil, namespaced([]string{"hello"}, nil), []string{"hello"}, []string{
			"hello-db is an account of this box (uid 121) that hello did not make",
			"hello-db is a group of this box (gid 121) that hello did not make",
			"hello-ops is a person's group or root's on this box (gid 1001)"}},
		{"an empty list owns nothing", namespaced([]string{}, nil), nil, nil, []string{
			"hello is an account", "hello-db is an account", "hello is a group", "hello-db is a group", "hello-ops is a person's group"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			own := AccountsOwned(c.installed, c.kept)
			if !slices.Equal(own, c.own) {
				t.Errorf("owned: %q, want %q", own, c.own)
			}
			problems := AccountProblems("hello", present, own)
			if len(problems) != len(c.problems) {
				t.Fatalf("problems:\n%s", strings.Join(problems, "\n"))
			}
			for i, p := range problems {
				if !strings.HasPrefix(p, c.problems[i]) {
					t.Errorf("problem %d: %q, want %q…", i, p, c.problems[i])
				}
			}
		})
	}

	// root's is refused even when a record names it
	root := []NamespaceAccount{{"hello", false, 0}}
	if p := AccountProblems("hello", root, []string{"hello"}); len(p) != 1 || !strings.HasPrefix(p[0], "hello is a person's account or root's on this box (uid 0)") {
		t.Errorf("root's: %q", p)
	}
}

// namespaced: an outside extension's record naming the namespace's accounts and folders it made, and holding units.
func namespaced(accounts, folders []string, units ...string) *Installed {
	var j Journal
	var seq int64
	assert := func(kind, key string) { j.Assert(Entry{Kind: kind, Key: key}, 1, &seq) }
	for _, a := range accounts {
		assert(KindAccount, a)
	}
	for _, f := range folders {
		assert(FolderKind(f), f)
	}
	for _, u := range units {
		assert(KindUnit, u)
	}
	return &Installed{V: RecordVersion, Origin: OriginOutside, Journal: j}
}
