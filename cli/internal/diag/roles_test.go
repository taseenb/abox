package diag

import "testing"

// The doctor's role models row names each role as the web does, from brand/roles.json (the triager), the
// models in the roles' order (R-PARITY-1).
func TestTheRoleModelsRowNamesTheRolesAsTheBrandDoes(t *testing.T) {
	models := mustDoc(t, `{"reviewer":"acme/flash","builder":"acme/flash","lead":"acme/flash","triage":"acme/pro"}`)
	want := "triager acme/pro, lead acme/flash, builder acme/flash, reviewer acme/flash"
	if got := rolesLine(models); got != want {
		t.Errorf("the role models row: %q, want %q", got, want)
	}
	if got := rolesLine(mustDoc(t, `{"triage":"acme/pro","lead":"acme/pro","builder":"acme/pro","reviewer":"acme/pro"}`)); got != "" {
		t.Errorf("one model for every role is no row: %q", got)
	}
}
