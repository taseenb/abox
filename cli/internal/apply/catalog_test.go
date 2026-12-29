package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/ext/hostcall"
	"github.com/taseenb/abox/cli/internal/sys"
)

// fixedHarness: a catalog whose harness's export answers one neutral catalog, recording each request.
type fixedHarness struct {
	answer string
	reqs   *[]string
}

func (f fixedHarness) Exec(_ context.Context, c hostcall.Call, _ sys.Cmd) (sys.Result, error) {
	*f.reqs = append(*f.reqs, c.Ext+" "+c.Export+" "+string(c.Request))
	return sys.Result{Stdout: []byte(`{"result":` + f.answer + `}`)}, nil
}

// The model catalog is the box's harness's catalog export answer, asked with its admin configuration file.
func TestTheModelCatalogIsTheHarnesssAnswer(t *testing.T) {
	w := newPluginWorld(t)
	var reqs []string
	w.b.Cat.Exec = fixedHarness{reqs: &reqs, answer: `{"providers":[{"id":"p","name":"P","key":{"env":["P_API_KEY"],"sealed":false},"custom":false,"api":"openai","base_url":"https://p.test"}],
		"models":[{"provider":"p","id":"m","name":"M","price":{"input":1,"output":2},"variants":["high"]}],"next":null}`}
	id, _, _ := w.b.catalogHarness("")
	if id == "" {
		t.Fatal("no harness")
	}
	admin := w.b.AdminDeployed()
	if a := w.b.harnessAdmin(); a != nil && a.File("config") != "" {
		if err := os.MkdirAll(admin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(admin, a.File("config")), []byte(`{"provider":{"mine":{}}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := w.b.ModelCatalog(box.CatalogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Providers) != 1 || !c.Providers[0].OneKey || !c.Providers[0].OpenAIStyle || len(c.Models) != 1 || c.Models[0].Ref != "p/m" ||
		c.Models[0].Cost == nil || strings.Join(c.Models[0].Variants, ",") != "high" {
		t.Errorf("catalog %+v", c)
	}
	if len(reqs) != 1 || !strings.HasPrefix(reqs[0], id+" catalog ") {
		t.Fatalf("requests %v", reqs)
	}
	if a := w.b.harnessAdmin(); a != nil && a.File("config") != "" && !strings.Contains(reqs[0], `\"provider\":{\"mine\":{}}`) {
		t.Errorf("the admin's configuration was not given: %s", reqs[0])
	}
}

func TestAModelCatalogThatCannotBeAsked(t *testing.T) {
	w := newPluginWorld(t)
	w.b.Cat.Harness = func(string) (string, string, []string) { return "", "", nil }
	if _, err := w.b.ModelCatalog(box.CatalogQuery{}); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("no harness: %v", err)
	}
	if _, ok := w.b.Cat.Ask(box.CatalogQuery{}); ok {
		t.Error("no harness answered")
	}
}

func TestTheBoxsCatalogKeepsItsAnswersBesideTheExportNames(t *testing.T) {
	w := newWorld(t, `{"schema_version":4}`)
	if w.b.Cat.ExportsDir == "" || w.b.Cat.ExportsDir != HostcallExportsDir(w.b.P) {
		t.Errorf("the catalog's folder: %q, want %q", w.b.Cat.ExportsDir, HostcallExportsDir(w.b.P))
	}
}
