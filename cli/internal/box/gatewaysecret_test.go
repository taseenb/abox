package box

import "testing"

// The store line is written as git's store helper writes it after each use (the port's colon as %3a), and read in that
// form, with a plain colon or %3A; anything else is not the gateway's line.
func TestTheGatewaysStoreLineInGitsOwnForm(t *testing.T) {
	line := string(GatewayStoreLine("abox-dev", []byte("s3cret")))
	if line != "http://abox-dev:s3cret@127.0.0.1%3a49383\n" {
		t.Fatalf("the line: %q", line)
	}
	for _, data := range []string{line, "http://abox-dev:s3cret@127.0.0.1:49383\n", "http://abox-dev:s3cret@127.0.0.1%3A49383\n",
		"http://abox-dev:s3cret@127.0.0.1%3a49383", "http://abox-dev:s3cret@127.0.0.1%3a49383\r\n", line + "http://abox-dev:other@127.0.0.1%3a49383\n"} {
		if sec, ok := GatewaySecretIn([]byte(data), "abox-dev"); !ok || string(sec) != "s3cret" {
			t.Errorf("%q: %q %v", data, sec, ok)
		}
	}
	for _, data := range []string{"", "http://abox-dev:@127.0.0.1%3a49383\n", "http://other:s3cret@127.0.0.1%3a49383\n",
		"http://abox-dev:s3cret@127.0.0.1%3a49384\n", "http://abox-dev:s3:cret@127.0.0.1%3a49383\n",
		"http://abox-dev:s3:cret@127.0.0.1%3a49383\n" + line} {
		if sec, ok := GatewaySecretIn([]byte(data), "abox-dev"); ok {
			t.Errorf("%q was read as the gateway's line: %q", data, sec)
		}
	}
}

// The person's other lines (git's store puts a new one first) do not hide the gateway's line, in either order, with
// either form of the port's colon.
func TestTheGatewaysLineAmongThePersonsOthers(t *testing.T) {
	other := "https://someone:tok3n@github.example\n"
	for _, gw := range []string{"http://abox-dev:s3cret@127.0.0.1%3a49383\n", "http://abox-dev:s3cret@127.0.0.1:49383\n"} {
		for _, data := range []string{other + gw, gw + other} {
			if sec, ok := GatewaySecretIn([]byte(data), "abox-dev"); !ok || string(sec) != "s3cret" {
				t.Errorf("%q: %q %v", data, sec, ok)
			}
		}
	}
}

// A new secret replaces only the gateway's line, or goes first when there is none; every other line is kept byte for
// byte, a last line without its newline too.
func TestANewSecretKeepsThePersonsOtherLines(t *testing.T) {
	a, b := "https://someone:tok3n@github.example\n", "https://x:y@z.example"
	line := string(GatewayStoreLine("abox-dev", []byte("new")))
	for data, want := range map[string]string{
		"":    line,
		a + b: line + a + b,
		a + "http://abox-dev:old@127.0.0.1:49383\n" + b:                                             a + line + b,
		"http://abox-dev:old@127.0.0.1%3a49383\n" + a + "http://abox-dev:older@127.0.0.1%3a49383\n": line + a + "http://abox-dev:older@127.0.0.1%3a49383\n",
		a + "http://abox-dev:old@127.0.0.1%3A49383":                                                 a + line,
		"http://other:old@127.0.0.1%3a49383\n":                                                      line + "http://other:old@127.0.0.1%3a49383\n",
	} {
		got := string(GatewayStoreWith([]byte(data), "abox-dev", []byte("new")))
		if got != want {
			t.Errorf("%q:\n%q\nwant %q", data, got, want)
		}
		if sec, ok := GatewaySecretIn([]byte(got), "abox-dev"); !ok || string(sec) != "new" {
			t.Errorf("%q: the new secret is not read back (%q)", got, sec)
		}
	}
}
