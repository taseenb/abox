package repoflow_test

import (
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/repoflow"
)

const peopleDoc = `{"repos": [{"slug": "o/a"}], "people": [{"name": "alice", "ids": ["github:alice"]}],
 "projects": [{"name": "shop", "repos": ["o/a"]}, {"name": "blog", "repos": [], "people": [{"name": "bob", "ids": ["github:bob", "slack:U1"]}]}]}`

func parsed(t *testing.T) any {
	t.Helper()
	doc, err := box.ParseDoc([]byte(peopleDoc))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func compact(doc any, key string) string {
	return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(doc, key))))
}

func projectPeople(t *testing.T, doc any, name string) string {
	t.Helper()
	for _, p := range box.FieldOf(doc, "projects").([]any) {
		if box.FieldOf(p, "name") == name {
			return strings.TrimSpace(string(box.FormatCompact(box.FieldOf(p, "people"))))
		}
	}
	t.Fatalf("no project %s", name)
	return ""
}

func TestAPersonIsAddedAndGetsMoreIDs(t *testing.T) {
	doc := parsed(t)
	added, err := repoflow.WithPerson(doc, "carol", []string{"github:carol"}, "", "f")
	if err != nil || added.Linked || added.Note != "" {
		t.Fatalf("add: %+v %v", added, err)
	}
	added, err = repoflow.WithPerson(doc, "Alice", []string{"slack:U024BE7LH"}, "", "f")
	if err != nil || !added.Linked || added.Name != "alice" {
		t.Fatalf("a listed name: %+v %v", added, err)
	}
	if got := compact(doc, "people"); got != `[{"name":"alice","ids":["github:alice","slack:U024BE7LH"]},{"name":"carol","ids":["github:carol"]}]` {
		t.Errorf("the box's list: %s", got)
	}
}

func TestAnAddIsRefused(t *testing.T) {
	for _, c := range []struct {
		name    string
		ids     []string
		project string
		want    string
	}{
		{"dan", []string{"github:ALICE"}, "", "github:ALICE is already on the box's list. It belongs to alice."},
		{"dan", []string{"slack:u1"}, "blog", "slack:u1 is already on blog's list. It belongs to bob."},
		{"dan", []string{"github:dan", "github:DAN"}, "", "github:DAN is given twice."},
		{"dan", []string{"dan"}, "", "dan is not a valid id. An id is SOURCE:HANDLE, as github:alice or slack:U024BE7LH."},
		{"dan", []string{"GitHub:dan"}, "", "GitHub:dan is not a valid id. An id is SOURCE:HANDLE, as github:alice or slack:U024BE7LH."},
		{"dan", nil, "", "dan needs one or more ids, as github:alice."},
		{"", []string{"github:dan"}, "", "A person's name is 1 to 64 printable characters, as alice."},
		{"dan", []string{"github:dan"}, "nope", "no project named nope. Run abox project list to see them"},
	} {
		doc := parsed(t)
		if _, err := repoflow.WithPerson(doc, c.name, c.ids, c.project, "f"); err == nil || err.Error() != c.want {
			t.Errorf("%v %s: %v, want %q", c.ids, c.project, err, c.want)
		}
		if got := compact(doc, "people"); got != `[{"name":"alice","ids":["github:alice"]}]` {
			t.Errorf("a refusal changed the list: %s", got)
		}
	}
}

// An id with an account replaces the same person's id without one; one fixed to another account stays, refused.
func TestAnIDIsFixedToItsAccount(t *testing.T) {
	doc := parsed(t)
	if _, err := repoflow.WithPerson(doc, "alice", []string{"github:alice#11", "slack:U2"}, "", "f"); err != nil {
		t.Fatal(err)
	}
	const fixed = `[{"name":"alice","ids":["github:alice#11","slack:U2"]}]`
	if got := compact(doc, "people"); got != fixed {
		t.Errorf("the fixed entry: %s", got)
	}
	for id, want := range map[string]string{
		"github:Alice#22": "github:Alice is account 22 now, and the box's list has it as account 11, so it may be another person. " +
			"To list the new account, remove github:Alice first.",
		"github:alice#11": "github:alice is already on the box's list. It belongs to alice.",
	} {
		if _, err := repoflow.WithPerson(doc, "alice", []string{id}, "", "f"); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", id, err, want)
		}
	}
	// another person's name never takes the entry over
	if _, err := repoflow.WithPerson(parsed(t), "dan", []string{"github:alice#11"}, "", "f"); err == nil || !strings.HasSuffix(err.Error(), "It belongs to alice.") {
		t.Errorf("another name: %v", err)
	}
	if got := compact(doc, "people"); got != fixed {
		t.Errorf("a refusal changed the list: %s", got)
	}
	if removed, err := repoflow.WithoutPerson(doc, "github:alice", "", "f"); err != nil || removed.Name != "alice" || compact(doc, "people") != `[{"name":"alice","ids":["slack:U2"]}]` {
		t.Errorf("removed by its name: %+v %v", removed, err)
	}
}

// A project with no list of its own gets one, and the answer's note says what that changes; the box's list stays.
func TestAProjectsNewListAndItsNote(t *testing.T) {
	doc := parsed(t)
	added, err := repoflow.WithPerson(doc, "alice", []string{"github:alice"}, "shop", "f")
	if err != nil || added.Note != "shop had no list of its own. Now only the people on it can act on shop's repositories." {
		t.Fatalf("shop's new list: %+v %v", added, err)
	}
	if got := projectPeople(t, doc, "shop"); got != `[{"name":"alice","ids":["github:alice"]}]` {
		t.Errorf("shop's list: %s", got)
	}
	if added, err := repoflow.WithPerson(doc, "carol", []string{"github:carol"}, "shop", "f"); err != nil || added.Note != "" {
		t.Errorf("a second add has no note: %+v %v", added, err)
	}
	if got := compact(doc, "people"); got != `[{"name":"alice","ids":["github:alice"]}]` {
		t.Errorf("the box's list changed: %s", got)
	}
}

func TestAPersonOrAnIDIsRemoved(t *testing.T) {
	doc := parsed(t)
	removed, err := repoflow.WithoutPerson(doc, "slack:U1", "blog", "f")
	if err != nil || removed.Name != "bob" || removed.Gone {
		t.Fatalf("an id: %+v %v", removed, err)
	}
	if got := projectPeople(t, doc, "blog"); got != `[{"name":"bob","ids":["github:bob"]}]` {
		t.Errorf("blog's list: %s", got)
	}
	removed, err = repoflow.WithoutPerson(doc, "GITHUB:BOB", "blog", "f")
	if err != nil || !removed.Gone {
		t.Fatalf("the last id: %+v %v", removed, err)
	}
	// the list stays, empty: blog's own list still replaces the box's, so nobody can act on its repositories
	if got := projectPeople(t, doc, "blog"); got != `[]` {
		t.Errorf("blog's list after its last person: %s", got)
	}
	if removed, err := repoflow.WithoutPerson(doc, "Alice", "", "f"); err != nil || removed.Name != "alice" {
		t.Fatalf("a name: %+v %v", removed, err)
	}
	if got := compact(doc, "people"); got != `[]` {
		t.Errorf("the box's list: %s", got)
	}
}

func TestARemoveIsRefused(t *testing.T) {
	for _, c := range []struct{ which, project, want string }{
		{"carol", "", "Nobody on the box's list is called carol. Run abox people list to see the lists."},
		{"github:carol", "blog", "github:carol is not on blog's list. Run abox people list to see the lists."},
		{"alice", "shop", "shop has no list of its own. Run abox people list to see the lists."},
		{"alice", "nope", "no project named nope. Run abox project list to see them"},
	} {
		if _, err := repoflow.WithoutPerson(parsed(t), c.which, c.project, "f"); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: %v, want %q", c.which, c.project, err, c.want)
		}
	}
}

// The list: the box's, then each project's own; a project with none is left out.
func TestThePeopleLists(t *testing.T) {
	doc := parsed(t)
	deployed := box.ConfigFrom(parsed(t))
	l := repoflow.PeopleOf(doc, deployed)
	if len(l.Lists) != 2 || l.Lists[0].Project != "" || l.Lists[1].Project != "blog" || !l.Lists[0].Deployed || !l.Lists[1].Deployed {
		t.Fatalf("the lists: %+v", l.Lists)
	}
	if _, err := repoflow.WithPerson(doc, "carol", []string{"github:carol"}, "", "f"); err != nil {
		t.Fatal(err)
	}
	if l := repoflow.PeopleOf(doc, deployed); l.Lists[0].Deployed || !l.Lists[1].Deployed {
		t.Errorf("not applied yet: %+v", l.Lists)
	}
	if l := repoflow.PeopleOf(doc, nil); l.Lists[0].Deployed {
		t.Errorf("nothing deployed: %+v", l.Lists)
	}
}
