package ops

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/clitest"
)

// released is the catalog a release has: without the test build's operations.
func released() []*Op {
	var out []*Op
	for _, op := range Catalog() {
		if !strings.HasPrefix(op.Name, "test.") {
			out = append(out, op)
		}
	}
	return out
}

func opsTS() string {
	var b strings.Builder
	b.WriteString(`// The web server's allow-list of the admin helper's operations, written from the CLI's catalog (cli/internal/ops) by
// TestTheWebsAllowListIsTheCatalog, which fails when the two differ. Do not edit: run
// ABOX_GOLDEN_UPDATE=1 go test ./internal/ops/ in cli/.

export interface OpSpec {
  readonly write: boolean;
  readonly sensitive: boolean;
  readonly timeout_s: number;
  /** The longest answer read, in bytes (default: admin.ts's ANSWER_MAX_BYTES). */
  readonly answer_max_bytes?: number;
  /** Asked only by the web server's own route (the browser hand-off's callback), never by POST /api/ops. */
  readonly callback?: boolean;
  /** A browser hand-off: the web server keeps the answer and names this callback operation to finish it. */
  readonly handoff?: string;
  /** Two steps: "plan" (writes nothing, answers a digest), then "apply" with that digest. */
  readonly plan?: boolean;
  /** Seconds the web server reuses a read's answer, for any session. */
  readonly cache_s?: number;
  /** A streaming read: events until it ends, asked by GET /api/stream/<op> (POST with body), never by POST /api/ops. */
  readonly stream?: boolean;
  /** A stream asked by POST /api/stream/<op>, its arguments the request's JSON body (at most 64 KiB), never by GET. */
  readonly body?: boolean;
  /** The box's harness's admin tree: a harness's page may ask it, a write too (a core write is refused to any other page). */
  readonly harness?: boolean;
  /** A write on a provider by its id (args.id): a harness's page may ask it for its own subscription provider only. */
  readonly subscription?: boolean;
  /** abox's own web UI asks it, an extension's page never (it spends a model outside the run budgets). */
  readonly no_page?: boolean;
  /** A read of a harness by its id (args.id): only that harness's own page may ask it, beside abox's own web UI. */
  readonly own_harness?: boolean;
  /** An answer's proposal may name it: the web's Review of one asks it with X-Abox-Via: ask (its audit line says so). */
  readonly proposed?: boolean;
}

export const OPS: Readonly<Record<string, OpSpec>> = {
`)
	for _, op := range released() {
		if op.CLIOnly {
			continue
		}
		answer := ""
		if op.AnswerMax > 0 {
			answer = fmt.Sprintf(", answer_max_bytes: %d", op.AnswerMax)
		}
		if op.Callback {
			answer += ", callback: true"
		}
		if op.Handoff != "" {
			answer += fmt.Sprintf(", handoff: %q", op.Handoff)
		}
		if op.Plan {
			answer += ", plan: true"
		}
		if op.CacheFor > 0 {
			answer += fmt.Sprintf(", cache_s: %d", int(op.CacheFor.Seconds()))
		}
		if op.Stream != nil {
			answer += ", stream: true"
		}
		if op.Body {
			answer += ", body: true"
		}
		if op.Harness {
			answer += ", harness: true"
		}
		if op.Subscription {
			answer += ", subscription: true"
		}
		if op.NoPage {
			answer += ", no_page: true"
		}
		if op.OwnHarness {
			answer += ", own_harness: true"
		}
		if op.Proposed {
			answer += ", proposed: true"
		}
		fmt.Fprintf(&b, "  %q: { write: %v, sensitive: %v, timeout_s: %d%s },\n", op.Name, op.Write, op.Sensitive, int(op.Timeout.Seconds()), answer)
	}
	b.WriteString("};\n")
	return b.String()
}

// The web server's operations file is generated from the catalog, never written by hand.
func TestTheWebsAllowListIsTheCatalog(t *testing.T) {
	t.Parallel()
	path, err := filepath.Abs(filepath.Join("..", "..", "..", "runner", "src", "web", "ops.ts"))
	if err != nil {
		t.Fatal(err)
	}
	got := opsTS()
	if os.Getenv("ABOX_GOLDEN_UPDATE") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := clitest.ReadGolden(t, path)
	if err != nil {
		t.Fatalf("%v (ABOX_GOLDEN_UPDATE=1 writes it)", err)
	}
	if got != string(want) {
		t.Errorf("%s is not the catalog's (ABOX_GOLDEN_UPDATE=1 go test ./internal/ops/ writes it):\n%s", path, got)
	}
	if strings.Contains(got, "test.") {
		t.Error("a test operation in the web's allow-list")
	}
	for _, name := range []string{"session.prepare", "session.push"} {
		if op := catalog[name]; op == nil || !op.CLIOnly || strings.Contains(got, `"`+name+`"`) {
			t.Errorf("%s is not a CLI-only operation out of the web's allow-list", name)
		}
	}
	for _, op := range released() {
		if op.Timeout%1e9 != 0 || op.CacheFor%1e9 != 0 {
			t.Errorf("%s: a timeout and a cache of whole seconds only (%v, %v)", op.Name, op.Timeout, op.CacheFor)
		}
	}
}

// The helper unit's RuntimeMaxSec kills an operation unaudited: above every Timeout with a minute for the audit.
func TestTheHelpersBackstopOutlastsEveryOperation(t *testing.T) {
	t.Parallel()
	unit, err := os.ReadFile(filepath.Join("..", "..", "..", "systemd", "abox-admin@.service"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^RuntimeMaxSec=(\d+)$`).FindSubmatch(unit)
	if m == nil {
		t.Fatal("abox-admin@.service has no RuntimeMaxSec")
	}
	secs, _ := strconv.Atoi(string(m[1]))
	backstop := time.Duration(secs) * time.Second
	for _, op := range Catalog() {
		if op.Timeout+time.Minute > backstop {
			t.Errorf("%s: its timeout %v and a minute pass the helper's RuntimeMaxSec %v", op.Name, op.Timeout, backstop)
		}
	}
}

// abox-admin.socket's MaxConnections is admin.ts's MAX_IN_FLIGHT plus MAX_STREAMS, so a full set of streams never shuts
// out a click.
func TestTheHelperSocketHoldsOpsAndStreams(t *testing.T) {
	t.Parallel()
	read := func(parts ...string) string {
		data, err := os.ReadFile(filepath.Join(append([]string{"..", "..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	number := func(text, pattern string) int {
		m := regexp.MustCompile(pattern).FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("no %s", pattern)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	socket := number(read("systemd", "abox-admin.socket"), `(?m)^MaxConnections=(\d+)$`)
	admin := read("runner", "src", "web", "admin.ts")
	ops := number(admin, `(?m)^export const MAX_IN_FLIGHT = (\d+);$`)
	streams := number(admin, `(?m)^export const MAX_STREAMS = (\d+);$`)
	if socket != ops+streams || socket != 8 {
		t.Errorf("MaxConnections %d, the web's %d operations and %d streams", socket, ops, streams)
	}
}

// config.write and skills.write steer the agents as config.replace does: both ask a fresh login on the web.
func TestTheSyncWritesAreSensitive(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"config.write", "skills.write", "config.replace"} {
		if !Must(name).Sensitive {
			t.Errorf("%s is not sensitive", name)
		}
	}
}
