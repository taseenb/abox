package box

import (
	"slices"
	"testing"
)

// AddSecret upserts by name (to the end), RemoveSecret drops every record of the name, SetSecretKey sets the mode.
func TestSecretEdits(t *testing.T) {
	in, err := ReadInstance([]byte(`{"schema":"abox/instance@1","schema_version":1,"secrets":{"key":null,"items":[` +
		`{"name":"gh_token","file":"/c/old","provenance":"adopted"},{"name":"x","file":"/c/x","provenance":"created"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.SecretKey() != "" {
		t.Errorf("a null key read as %q", in.SecretKey())
	}
	in.AddSecret("gh_token", "/c/new", ProvenanceCreated)
	in.SetSecretKey("tpm2")
	want := []InstanceSecret{{"x", "/c/x", "created"}, {"gh_token", "/c/new", "created"}}
	if !slices.Equal(in.Secrets.Items, want) || in.SecretKey() != "tpm2" {
		t.Fatalf("%+v %q", in.Secrets.Items, in.SecretKey())
	}
	in.RemoveSecret("gh_token")
	in.RemoveSecret("absent")
	if !slices.Equal(in.Secrets.Items, want[:1]) {
		t.Errorf("%+v", in.Secrets.Items)
	}
}

func TestSecretProvenance(t *testing.T) {
	in, err := ReadInstance([]byte(`{"secrets":{"items":[{"name":"a","provenance":"adopted"},{"name":"a","provenance":"created"},{"name":"b"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p := in.SecretProvenance("a"); p != "adopted" {
		t.Errorf("the first record decides: %q", p)
	}
	if p := in.SecretProvenance("b"); p != "" {
		t.Errorf("no provenance: %q", p)
	}
	if p := in.SecretProvenance("c"); p != "" {
		t.Errorf("no record: %q", p)
	}
}
