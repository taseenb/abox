package client

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/taseenb/abox/cli/internal/cli"
	"github.com/taseenb/abox/cli/internal/clitest"
)

var opSecret = []cli.SecretFlag{{Name: "secret", Keyed: true}}

// Only declared secret flags are rewritten; one after -- is refused; - is "standard input".
func TestOnlyDeclaredSecretFlagsAreRewritten(t *testing.T) {
	h := clitest.New(nil)
	words := []string{"github", "--secret", "k=/p"}
	if args, stdin, err := clientSecret(h.Env, nil, words); err != nil || stdin != nil || !slices.Equal(args, words) {
		t.Errorf("an undeclared verb's --secret was touched: %q %v %v", args, stdin, err)
	}
	if _, _, err := clientSecret(h.Env, opSecret, []string{"x", "y", "--", "--secret", "k=/p"}); err == nil || !strings.Contains(err.Error(), "read on the box") {
		t.Errorf("--secret after -- was taken: %v", err)
	}
	h.Env.In = strings.NewReader(strings.Repeat("y", 5000))
	if _, _, err := clientSecret(h.Env, opSecret, []string{"x", "y", "--secret", "k=-"}); err == nil || !strings.Contains(err.Error(), "standard input is longer") {
		t.Errorf("an over-long k=- does not name standard input: %v", err)
	}
}

// --secret KEY=PATH names a client file sent on stdin as KEY=-; KEY=- and a second file are refused.
func TestAForwardedSecretFileIsReadOnTheClient(t *testing.T) {
	h := clitest.New(nil)
	path := filepath.Join(t.TempDir(), "k.pem")
	if err := os.WriteFile(path, []byte("not a real key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, form := range [][]string{{"--secret", "key=" + path}, {"--secret=key=" + path}} {
		args, stdin, err := clientSecret(h.Env, opSecret, append([]string{"github", "set_app", "app_id=1"}, form...))
		if err != nil || stdin == nil {
			t.Fatalf("%v: %v", form, err)
		}
		data, _ := io.ReadAll(stdin)
		want := []string{"github", "set_app", "app_id=1", "--secret", "key=-"}
		if len(form) == 1 {
			want = []string{"github", "set_app", "app_id=1", "--secret=key=-"}
		}
		if string(data) != "not a real key\n" || !slices.Equal(args, want) {
			t.Errorf("%v: args %q stdin %q", form, args, data)
		}
	}
	if args, stdin, err := clientSecret(h.Env, opSecret, []string{"github", "status"}); err != nil || stdin != nil || len(args) != 2 {
		t.Errorf("no secret: %q %v %v", args, stdin, err)
	}
	h.Env.In = strings.NewReader("piped key\n")
	if args, stdin, err := clientSecret(h.Env, opSecret, []string{"github", "set_app", "--secret", "key=-"}); err != nil || stdin == nil || args[3] != "key=-" {
		t.Fatalf("KEY=-: %q %v", args, err)
	} else if data, _ := io.ReadAll(stdin); string(data) != "piped key\n" {
		t.Errorf("KEY=- sent %q", data)
	}
	big := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 5000)), 0o600); err != nil {
		t.Fatal(err)
	}
	h.Env.In = strings.NewReader(strings.Repeat("y", 5000))
	if _, _, err := clientSecret(h.Env, opSecret, []string{"github", "set_app", "--secret", "key=-"}); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("an over-long KEY=- was taken (cut): %v", err)
	}
	if _, _, err := clientSecret(h.Env, opSecret, []string{"github", "set_app", "--secret", "key=" + big}); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("an over-long file was taken: %v", err)
	}
	for _, bad := range [][]string{{"--secret", "key=-", "--secret", "b=-"}, {"--secret", "a=" + path, "--secret", "b=" + path}, {"--secret", "key=/nowhere/x"}} {
		if _, _, err := clientSecret(h.Env, opSecret, bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
