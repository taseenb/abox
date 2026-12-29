package box

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
)

// cli/testdata/upgrade-vectors.json: the recorded answers (the schema version and the snapshot record).

type upgradeVector struct {
	Class  string          `json:"class"`
	Args   json.RawMessage `json:"args"`
	Input  *string         `json:"input"`
	Output *string         `json:"output"`
	Stdout string          `json:"stdout"`
	Status int             `json:"status"`
}

func loadUpgradeVectors(t *testing.T, class string) []upgradeVector {
	t.Helper()
	data, err := os.ReadFile("../../testdata/upgrade-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []upgradeVector
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	var vs []upgradeVector
	for _, v := range all {
		if v.Class == class {
			vs = append(vs, v)
		}
	}
	if len(vs) < 5 {
		t.Fatalf("only %d %s vectors", len(vs), class)
	}
	return vs
}

func vectorName(t *testing.T, v upgradeVector) string {
	t.Helper()
	var a struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(v.Args, &a); err != nil {
		t.Fatal(err)
	}
	return a.Name
}

func TestConfigSchemaVersionOf(t *testing.T) {
	for _, v := range loadUpgradeVectors(t, "config-schema-version") {
		name := vectorName(t, v)
		var in []byte
		if v.Input != nil {
			in = []byte(*v.Input)
		}
		want, err := strconv.Atoi(v.Stdout)
		if err != nil {
			t.Fatalf("%s: recorded %q", name, v.Stdout)
		}
		if got := ConfigSchemaVersionOf(in); got != want {
			t.Errorf("%s: schema version %d, want %d", name, got, want)
		}
	}
}
