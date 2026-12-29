package ext

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// An entry's exports are read by importing it under Node 26's permission model (folder read-only; no write, network,
// child process or worker), by ext validate and again on the box before an add or update applies anything (as the
// extension's account, sandboxed).

// ExportsScript prints the entry's exports by kind, or the Node version when older than 26 (no network rule), importing
// nothing then. It reads a mark on stdin before the import and answers on one line after it: the entry shares stdout
// but cannot learn the mark, so it cannot forge the answer. The writer, JSON.stringify and Object.keys are bound before
// the import. A convenience, not a boundary: an entry can defeat it on purpose (its code is trusted with its ops).
const ExportsScript = `import { pathToFileURL } from "node:url";
import { format } from "node:util";
import { readFileSync } from "node:fs";
const write = process.stdout.write.bind(process.stdout);
const stringify = JSON.stringify;
const keys = Object.keys;
const freeze = Object.freeze;
const mark = readFileSync(0, "utf8").trim();
const answer = (v) => write(mark + " " + stringify(v) + "\n");
for (const k of ["log", "info", "debug"]) console[k] = (...a) => void process.stderr.write(format(...a) + "\n");
if (Number(process.versions.node.split(".")[0]) < 26) {
  answer({ node: process.versions.node });
} else {
  const m = await import(pathToFileURL(process.argv[1]).href);
  const names = (o) => freeze(o && typeof o === "object" ? keys(o).filter((k) => typeof o[k] === "function") : []);
  const fn = (k) => freeze(typeof m[k] === "function" ? [k] : []);
  answer({ exports: { op: names(m.ops), service: names(m.services), check: names(m.checks), backup: fn("backup"), restore: fn("restore") } });
}
`

// ExportsArgs: node's words importing dir's entry under the permission model.
func ExportsArgs(dir, entry string) []string {
	return []string{"--no-warnings", "--permission", "--allow-fs-read=" + dir, "--input-type=module", "-e", ExportsScript, dir + "/" + entry}
}

func NewExportsMark() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "abox-mark-" + hex.EncodeToString(b[:])
}

// MissingExports reads the answer after mark: what m names that the entry does not export, one problem each; old when
// Node was older than 26. An unreadable answer is an error.
func MissingExports(m *Manifest, out []byte, mark string) (problems []string, old bool, err error) {
	var got struct {
		Node    string              `json:"node"`
		Exports map[string][]string `json:"exports"`
	}
	var line string
	for l := range strings.Lines(string(out)) {
		if rest, ok := strings.CutPrefix(l, mark+" "); ok {
			line = rest
		}
	}
	if line == "" || json.Unmarshal([]byte(line), &got) != nil {
		return nil, false, fmt.Errorf("extension %s: %s's exports could not be read", m.ID, m.Entry)
	}
	if got.Exports == nil {
		return nil, true, nil
	}
	want := m.EntryExports()
	for _, kind := range []string{KindOp, KindService, KindCheck, HookBackup, HookRestore} {
		for _, name := range want[kind] {
			if slices.Contains(got.Exports[kind], name) {
				continue
			}
			if kind == HookBackup || kind == HookRestore {
				problems = append(problems, fmt.Sprintf("extension %s: data.%s: %s exports no %s function", m.ID, kind, m.Entry, kind))
			} else {
				problems = append(problems, fmt.Sprintf("extension %s: %s exports no %s %q", m.ID, m.Entry, kind, name))
			}
		}
	}
	return problems, false, nil
}

// ImportProperties: the unit importing m's entry on the box: an op's account and sandbox, no network, credential or
// state folder, bounded by timeout.
func (m *Manifest) ImportProperties(unit string, s Sandbox, timeout int) []string {
	out := []string{"DynamicUser=yes", "User=" + m.ID, "KillMode=mixed", "SyslogIdentifier=abox-exports-" + m.ID, SandboxUMask}
	out = append(out, s.lines(m, unit, false, false, true)...)
	return append(out, "RuntimeMaxSec="+strconv.Itoa(timeout))
}
