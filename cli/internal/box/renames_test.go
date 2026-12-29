package box

import "testing"

// A name renamed away leads to the project's name now; a chain that comes back to it leads nowhere.
func TestRenamedTo(t *testing.T) {
	r := []ProjectRename{{From: "shop", To: "store"}, {From: "store", To: "mall"}}
	for name, want := range map[string]string{"shop": "mall", "store": "mall", "mall": "", "other": ""} {
		if got := RenamedTo(r, name); got != want {
			t.Errorf("RenamedTo(%s) = %q, want %q", name, got, want)
		}
	}
	back := []ProjectRename{{From: "shop", To: "store"}, {From: "store", To: "shop"}}
	if got := RenamedTo(back, "shop"); got != "" {
		t.Errorf("shop came back to shop, yet RenamedTo says %q", got)
	}
	if got := RenamedTo(back, "store"); got != "shop" {
		t.Errorf("RenamedTo(store) = %q, want shop", got)
	}
}

// A renamed project's slot roots keep the bank of the first name in its chain; a
// chain that comes back to a name is one project with no loop; a name added again after it was renamed away (a
// renames file edited by hand) starts its own bank, and a walk never reaches a name another
// configured project has now.
func TestARenamedProjectKeepsItsBank(t *testing.T) {
	c := &Config{Repos: []Repo{{Slug: "acme/web"}}, Projects: []Project{{Name: "mall", Repos: []string{"acme/web"}}}}
	chain := []ProjectRename{{From: "shop", To: "store"}, {From: "store", To: "mall"}}
	if got := c.ProjectBank(chain, "mall"); got != "project.shop" {
		t.Errorf("mall's bank: %s, want project.shop", got)
	}
	if got := c.ProjectBank(nil, "mall"); got != "project.mall" {
		t.Errorf("a project never renamed: %s", got)
	}
	trees := c.ProjectTrees("/w", chain)
	if len(trees) != 2*(SlotMax+1) || trees[0] != (ProjectTree{"/w/project.mall@0", "project.shop"}) ||
		trees[1] != (ProjectTree{"/w/project.mall@0/web", "acme__web"}) {
		t.Errorf("the renamed project's trees: %+v", trees)
	}
	back := []ProjectRename{{From: "shop", To: "store"}, {From: "store", To: "shop"}, {From: "shop", To: "store"}, {From: "store", To: "shop"}}
	if got := c.ProjectBank(back, "shop"); got != "project.shop" {
		t.Errorf("shop, store, shop: %s, want project.shop", got)
	}
	if got := c.ProjectBank(back[:3], "store"); got != "project.shop" {
		t.Errorf("shop, store, shop, store: %s, want project.shop", got)
	}
	again := []ProjectRename{{From: "shop", To: "store"}, {From: "store", To: "mall"}} // then a new store was added
	if got := c.ProjectBank(again, "store"); got != "project.store" {
		t.Errorf("a store added after store was renamed away: %s, want project.store", got)
	}
	taken := &Config{Projects: []Project{{Name: "shop"}, {Name: "store"}}} // shop added again
	if got := taken.ProjectBank([]ProjectRename{{From: "shop", To: "store"}}, "store"); got != "project.store" {
		t.Errorf("a walk to another project's name: %s, want project.store", got)
	}
}
