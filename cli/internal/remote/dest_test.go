package remote

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseDest(t *testing.T) {
	cases := []struct {
		in   string
		want Dest
		args []string
	}{
		{"prod", Dest{"prod", 0}, []string{"--", "prod"}},
		{"admin@box.example.com", Dest{"admin@box.example.com", 0}, []string{"--", "admin@box.example.com"}},
		{"admin@box:2222", Dest{"admin@box", 2222}, []string{"-p", "2222", "--", "admin@box"}},
		{"ssh://admin@box:2222", Dest{"admin@box", 2222}, []string{"-p", "2222", "--", "admin@box"}},
		{"ssh://box", Dest{"box", 0}, []string{"--", "box"}},
		{"admin@[::1]:2222", Dest{"admin@::1", 2222}, []string{"-p", "2222", "--", "admin@::1"}},
		{"[fe80::1]", Dest{"fe80::1", 0}, []string{"--", "fe80::1"}},
		{"10.0.0.7", Dest{"10.0.0.7", 0}, []string{"--", "10.0.0.7"}},
		{"Box_1.local", Dest{"Box_1.local", 0}, []string{"--", "Box_1.local"}},
	}
	for _, c := range cases {
		got, err := ParseDest(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseDest(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
			continue
		}
		if args := got.Args(); !reflect.DeepEqual(args, c.args) {
			t.Errorf("%q: Args = %v, want %v", c.in, args, c.args)
		}
	}
}

// The destination ends up on an ssh command line: it must never be able to turn into an option or a second command.
func TestParseDestRefusesWhatCouldBeAnOptionOrACommand(t *testing.T) {
	cases := map[string]string{
		"":                            "the destination is empty",
		"ssh://":                      "the destination is empty",
		"-oProxyCommand=touch /tmp/x": "starts with a dash",
		"-J":                          "starts with a dash",
		"ssh://-oProxyCommand=evil":   "starts with a dash",
		"host name":                   "characters",
		"host;rm -rf /":               "characters",
		"$(id)@host":                  "characters",
		"host\n":                      "characters",
		"host\x1b[2J":                 "characters",
		"user@host/path":              "characters",
		"ssh://host/path":             "characters",
		"`id`":                        "characters",
		"@host":                       "no user before the @",
		"user@":                       "no host",
		"admin@box:0":                 "not a port",
		"admin@box:70000":             "not a port",
		"admin@box:ssh":               "not a port",
		"admin@::1":                   "without brackets",
		"admin@[::1":                  "not closed",
		"admin@[::1]x":                "unexpected text",
		"admin@[::1]:99999":           "not a port",
	}
	for in, want := range cases {
		if got, err := ParseDest(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseDest(%q) = %+v, %v; want an error containing %q", in, got, err, want)
		}
	}
}
