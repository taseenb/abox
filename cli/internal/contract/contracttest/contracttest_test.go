package contracttest

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func get(t *testing.T, c *http.Client, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, strings.TrimSpace(string(out))
}

func TestTheRegistryIsTheReleases(t *testing.T) {
	if _, err := os.Stat(filepath.Join(Registry(t), "repo-host@1", "contract.json")); err != nil {
		t.Fatal(err)
	}
}

func TestAProviderGoesDownAndComesBack(t *testing.T) {
	sock := filepath.Join(ShortDir(t), "p.sock")
	s := Serve(t, sock, &RepoHostFake{})
	s.Close()
	if _, err := Client(sock).Get("http://repo-host/health"); err == nil {
		t.Fatal("a closed provider answered")
	}
	Serve(t, sock, &RepoHostFake{})
	if status, _ := get(t, Client(sock), "GET", "http://repo-host/health", ""); status != 200 {
		t.Fatalf("%d", status)
	}
}
