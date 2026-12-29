package clitest

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"testing"
)

// AuditLine is what a test checks of an audit line (clitest cannot import ops, whose tests import clitest).
type AuditLine struct {
	Op      string         `json:"op"`
	Outcome string         `json:"outcome"`
	Args    map[string]any `json:"args"`
	Via     string         `json:"via"`
	Actor   struct {
		User string `json:"user"`
	} `json:"actor"`
}

func AuditLines(t testing.TB, path string) []AuditLine {
	t.Helper()
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []AuditLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l AuditLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("a line of the audit trail that is not JSON: %q", sc.Text())
		}
		out = append(out, l)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
