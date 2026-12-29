package contract_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/taseenb/abox/cli/internal/contract"
	"github.com/taseenb/abox/cli/internal/contract/contracttest"
)

// registry: the release's contracts/, from this package's folder.
var registry = filepath.Join("..", "..", "..", contract.RegistryDir)

func memory(t *testing.T) *contract.Contract {
	t.Helper()
	c, err := contract.Load(os.ReadFile, registry, "memory@1")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMemoryContract(t *testing.T) {
	c := memory(t)
	if c.Binding != contract.Single || c.Risk.Level != "low" {
		t.Errorf("binding %s, risk %s", c.Binding, c.Risk.Level)
	}
	if got := strings.Join(slices.Sorted(maps.Keys(c.Operations)), " "); got != "banks health recall reflect retain" {
		t.Errorf("operations %s", got)
	}
}

// trigger@1 and repo-host@1: providing either is elevated; trigger@1 has the channel's steps.
func TestEventsAndRepoHostContracts(t *testing.T) {
	for _, c := range []struct {
		name, binding, provide, operations string
	}{
		{name: "trigger@1", binding: contract.Multi, provide: "can start agent runs",
			operations: "ack context health items open prepare reopen reply shown status"},
		{name: "repo-host@1", binding: contract.Single, provide: "holds code-host credentials",
			operations: "access account change changes checks credential draft feedback health remote repo"},
	} {
		k, err := contract.Load(os.ReadFile, registry, c.name)
		if err != nil {
			t.Fatal(err)
		}
		if k.Binding != c.binding || k.Risk != (contract.Risk{Level: "elevated", Text: c.provide}) {
			t.Errorf("%s: binding %s, risk %+v", c.name, k.Binding, k.Risk)
		}
		if got := strings.Join(slices.Sorted(maps.Keys(k.Operations)), " "); got != c.operations {
			t.Errorf("%s: operations %s, want %s", c.name, got, c.operations)
		}
	}
}

// agent-harness@1: multi (the configuration's harness names the default); providing it is elevated; its fourteen
// operations, ask, ask_stream and handoff among them.
func TestAgentHarnessContract(t *testing.T) {
	c, err := contract.Load(os.ReadFile, registry, "agent-harness@1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Binding != contract.Multi || c.Risk != (contract.Risk{Level: "elevated", Text: "runs the agents"}) {
		t.Errorf("binding %s, risk %+v", c.Binding, c.Risk)
	}
	want := "ask ask_stream catalog cost create handoff health interrupt messages models permissions prompt session tree"
	if got := strings.Join(slices.Sorted(maps.Keys(c.Operations)), " "); got != want {
		t.Errorf("operations %s, want %s", got, want)
	}
	if r := c.Operations["ask"]; len(r) != 1 || r[0].Method != "POST" || r[0].Path != "/ask" {
		t.Errorf("ask's route %+v, want POST /ask", r)
	}
	if r := c.Operations["ask_stream"]; len(r) != 1 || r[0].Method != "POST" || r[0].Path != "/ask/stream" {
		t.Errorf("ask_stream's route %+v, want POST /ask/stream", r)
	}
	if r := c.Operations["handoff"]; len(r) != 1 || r[0].Method != "POST" || r[0].Path != "/session/handoff" {
		t.Errorf("handoff's route %+v, want POST /session/handoff", r)
	}
}

// Every registry contract states its facts, each key given (a contract.json without one is refused here, though Parse
// takes no optional key as none): its transport (memory@1 alone on a URL, the others on a socket, each with its group),
// its revision and its optional operations (repo-host@1's access and account,agent-harness@1's ask_stream).
func TestEveryRegistryContractStatesItsFacts(t *testing.T) {
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	optional := map[string][]string{"repo-host@1": {"access", "account"}, "agent-harness@1": {"ask_stream"}, "trigger@1": {"reopen"}}
	seen := 0
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		seen++
		file := filepath.Join(registry, e.Name(), contract.File)
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err != nil {
			t.Fatal(err)
		}
		c, err := contract.Load(os.ReadFile, registry, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"transport", "revision", "optional"}
		if c.Transport == contract.Socket {
			want = append(want, "group")
		}
		for _, k := range want {
			if _, ok := keys[k]; !ok {
				t.Errorf("%s has no %q", file, k)
			}
		}
		transport := contract.Socket
		if e.Name() == "memory@1" {
			transport = contract.URL
		}
		// repo-host@1 revision 2: access' credential, checks' about and repo; 3: access' paths; 4: account; trigger@1
		// revision 2: a person's account; agent-harness@1 revision 2: the optional ask_stream
		revision := 1
		if r, ok := map[string]int{"repo-host@1": 4, "trigger@1": 2, "agent-harness@1": 2}[e.Name()]; ok {
			revision = r
		}
		if c.Transport != transport || c.Revision != revision {
			t.Errorf("%s: transport %q, revision %d; want %q, %d", e.Name(), c.Transport, c.Revision, transport, revision)
		}
		if !slices.Equal(c.Optional, optional[e.Name()]) {
			t.Errorf("%s: optional %q, want %q", e.Name(), c.Optional, optional[e.Name()])
		}
	}
	if seen != 5 {
		t.Errorf("%d contracts, want 5", seen)
	}
}

// run-state@1 alone is the core's: agentd provides it, on a socket, and consuming it is low; every other contract is
// an extension's, with risk.provide.
func TestOnlyRunStateIsTheCores(t *testing.T) {
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		c, err := contract.Load(os.ReadFile, registry, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if e.Name() != "run-state@1" {
			if c.IsCore() || c.Risk.Level == "" || c.ConsumeRisk != (contract.Risk{}) {
				t.Errorf("%s: core %v, risk %+v, consume %+v", e.Name(), c.IsCore(), c.Risk, c.ConsumeRisk)
			}
			continue
		}
		seen = true
		if !c.IsCore() || c.Binding != contract.Single || c.Transport != contract.Socket || c.Group != "abox-run-state-1" ||
			c.ConsumeRisk.Level != "low" || c.Risk != (contract.Risk{}) {
			t.Errorf("run-state@1: %+v", c)
		}
		if got := sortedOps(c.Operations); !slices.Equal(got, []string{"events", "health", "runs", "tasks"}) {
			t.Errorf("run-state@1's operations %q", got)
		}
	}
	if !seen {
		t.Error("the registry has no run-state@1")
	}
}

func sortedOps(ops map[string][]contract.Route) []string {
	out := make([]string, 0, len(ops))
	for k := range ops {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// agent-harness@1 alone is provided as the agents; every other provider is a system service of its own.
func TestOnlyAgentHarnessIsProvidedAsTheAgents(t *testing.T) {
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		c, err := contract.Load(os.ReadFile, registry, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if e.Name() == "agent-harness@1" {
			want, seen = contract.AgentsAccount, true
		}
		if c.ProviderAccount != want {
			t.Errorf("%s: provider_account %q, want %q", e.Name(), c.ProviderAccount, want)
		}
	}
	if !seen {
		t.Error("the registry has no agent-harness@1")
	}
}

// Each contract's fake.ts, started with Node on a socket, answers each operation (first route, each * and ** one
// segment, empty JSON body) with a 2xx, and a route outside the contract with a 404. Skipped without a Node that strips
// types.
func TestEveryRegistryFakeAnswersEachOperation(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	strip, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if exec.CommandContext(strip, node, "-e", "process.exit(process.features.typescript ? 0 : 1)").Run() != nil {
		t.Skip("this node does not run TypeScript as it is")
	}
	entries, err := os.ReadDir(registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			t.Parallel()
			c, err := contract.Load(os.ReadFile, registry, e.Name())
			if err != nil {
				t.Fatal(err)
			}
			// memory@1 is served on a URL (a loopback port), the others on a socket
			client, base := &http.Client{}, ""
			if e.Name() == "memory@1" {
				base = startFake(t, node, filepath.Join(registry, e.Name(), "fake.ts"), "0")
			} else {
				socket := filepath.Join(contracttest.ShortDir(t), "fake.sock")
				startFake(t, node, filepath.Join(registry, e.Name(), "fake.ts"), socket)
				client, base = contracttest.Client(socket), "http://fake"
			}
			client.Timeout = 5 * time.Second
			ask := func(method, path string) (int, string) {
				var body io.Reader
				if method != http.MethodGet && method != http.MethodDelete {
					body = strings.NewReader("{}")
				}
				req, err := http.NewRequest(method, base+path, body)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				res, err := client.Do(req)
				if err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
				defer res.Body.Close()
				out, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
				return res.StatusCode, string(out)
			}
			for _, op := range slices.Sorted(maps.Keys(c.Operations)) {
				r := c.Operations[op][0]
				path := strings.NewReplacer("/**", "/x", "/*", "/x").Replace(r.Path)
				if status, out := ask(r.Method, path); status < 200 || status > 299 {
					t.Errorf("%s: %s %s: %d %s", op, r.Method, path, status, out)
				}
			}
			if status, _ := ask(http.MethodGet, "/not-an-operation"); status != http.StatusNotFound {
				t.Errorf("a route outside the contract: %d, want 404", status)
			}
		})
	}
}

// startFake starts `node fake.ts AT`, waits at most 5 s for it to listen, and returns where.
func startFake(t *testing.T, node, fake, at string) string {
	t.Helper()
	cmd := exec.Command(node, fake, at)
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	listening := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			if where, ok := strings.CutPrefix(s.Text(), "listening "); ok {
				listening <- where
				_, _ = io.Copy(io.Discard, stdout)
				return
			}
		}
		listening <- ""
	}()
	select {
	case where := <-listening:
		if where == "" {
			t.Fatalf("%s exited before it listened: %s", fake, stderr.String())
		}
		return where
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not listen within 5 s: %s", fake, stderr.String())
	}
	return ""
}

// lockedBuffer: a process's stderr, read while it may still write.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
