package setupcli

import (
	"context"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/remote"
	"github.com/taseenb/abox/cli/internal/sys"
)

// A request for this box from an Env that cannot name its own abox is an error, not a
// panic.
func TestExecOnThisBoxWithNoExecutableIsAnError(t *testing.T) {
	e := &cli.Env{}
	_, err := Exec(context.Background(), nil, e, sys.Session{}, remote.Request{Verb: []string{"ext", "words"}})
	if err == nil || !strings.Contains(err.Error(), "cannot find this abox") {
		t.Fatalf("err %v", err)
	}
}
