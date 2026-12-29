package extcmd

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/taseenb/abox/cli/internal/adminfiles"
	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/extflow"
	"github.com/taseenb/abox/cli/internal/flow"
	"github.com/taseenb/abox/cli/internal/ops"
	"github.com/taseenb/abox/cli/internal/sys"
)

// harnessModel: the default model `ext add` sets for a harness (--model REF). With none, on a terminal and without
// --yes, a harness added beside another is asked its model; an empty answer adds it with none, which the doctor warns
// of. A first harness, one already in the file, and one whose models --set names are never asked. The model is checked
// on the harness's own catalog, as the install's question checks it: an answer it lacks is asked again, three times at
// most; --model (or --set models.default) it lacks is kept, with a warning.
func harnessModel(ctx context.Context, e *cli.Env, r *addRequest, v *extflow.View, id string) (string, error) {
	if ref := cmp.Or(r.model, ops.SetModel(r.set)); ref != "" && box.IsHarness(id) && !v.Config[id] {
		if missing := modelMissing(ctx, e, id, ref); missing != "" {
			e.Warnf("%s. Set another with sudo abox model set --harness %s default PROVIDER/MODEL", missing, id)
		}
	}
	if r.model != "" || r.yes || !box.IsHarness(id) || v.Config[id] || setsModels(r.set) || !cli.CanAsk(e) || !besideAnother(v, id) {
		return r.model, nil
	}
	name := id
	if m := v.Cat[id]; m != nil && m.Name != "" {
		name = m.Name
	}
	for range 3 {
		answer, err := e.Prompt.Ask(fmt.Sprintf("%s's default model, provider/model (empty: none for now): ", name))
		if err != nil {
			return "", err
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return "", nil
		}
		if !box.ModelRefOK(answer) {
			return "", flow.Usagef("%q is not a model: it is provider/model or provider/model#variant. Nothing was added", answer)
		}
		missing := modelMissing(ctx, e, id, answer)
		if missing == "" {
			return answer, nil
		}
		fmt.Fprintf(e.Err, "%s\n", missing)
	}
	return "", nil
}

// modelMissing: why harness id's own catalog lacks model ref, "" when it has it or cannot tell (the box checks it when
// it starts). The catalog answers from the release's manifest before the harness is added. A test replaces it.
var modelMissing = func(ctx context.Context, e *cli.Env, id, ref string) string {
	quiet := e.Logged().Env
	quiet.Err, quiet.Prompt = discard{}, sys.NoPrompt{}
	b, _, err := adminfiles.ApplyBox(ctx, &quiet, "")
	if err != nil {
		return ""
	}
	why, _ := box.ModelMissing(b.ProviderConfig().ForHarness(id), b.CatalogOf(id), ref)
	return why
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// besideAnother: the admin's file holds a harness other than id.
func besideAnother(v *extflow.View, id string) bool {
	for _, other := range box.HarnessIDs() {
		if other != id && v.Config[other] {
			return true
		}
	}
	return false
}

// setsModels: --set names the harness's models (models.default=REF).
func setsModels(set []string) bool {
	for _, kv := range set {
		if strings.HasPrefix(kv, "models") {
			return true
		}
	}
	return false
}
