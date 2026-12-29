package box

import (
	"strings"
	"testing"
)

func TestTheSuffixListIsWhole(t *testing.T) {
	for _, want := range []string{"// ===BEGIN ICANN DOMAINS===", "// ===BEGIN PRIVATE DOMAINS===", "// VERSION: ",
		"Mozilla Public\n// License, v. 2.0"} {
		if !strings.Contains(suffixList, want) {
			t.Errorf("the list has no %q", want)
		}
	}
	r := theSuffixes()
	if len(r.exact) < 9000 || len(r.wildcard) < 100 || len(r.exception) < 5 {
		t.Errorf("rules: %d exact, %d wildcard, %d exception", len(r.exact), len(r.wildcard), len(r.exception))
	}
}

func TestThePublicSuffixOfAHost(t *testing.T) {
	for host, want := range map[string]string{
		"com": "com", "example.com": "com", "www.example.com": "com",
		"example.uk.com": "uk.com", "a.b.example.uk.com": "uk.com",
		"test.ac": "ac", "mm": "mm", "c.mm": "c.mm", "a.b.c.mm": "c.mm",
		"test.jp": "jp", "www.test.jp": "jp", "test.ac.jp": "ac.jp", "test.kyoto.jp": "kyoto.jp", "ide.kyoto.jp": "ide.kyoto.jp",
		"b.ide.kyoto.jp": "ide.kyoto.jp", "c.kobe.jp": "c.kobe.jp", "b.c.kobe.jp": "c.kobe.jp", "city.kobe.jp": "kobe.jp",
		"www.city.kobe.jp": "kobe.jp",
		"test.ck":          "test.ck", "b.test.ck": "test.ck", "www.ck": "ck", "www.www.ck": "ck",
		"us": "us", "test.us": "us", "test.ak.us": "ak.us", "www.test.k12.ak.us": "k12.ak.us",
		"xn--85x722f.com.cn": "com.cn", "xn--85x722f.xn--55qx5d.cn": "xn--55qx5d.cn",
		"www.xn--85x722f.xn--55qx5d.cn": "xn--55qx5d.cn", "shishi.xn--55qx5d.cn": "xn--55qx5d.cn", "xn--fiqs8s": "xn--fiqs8s",
		"shishi.xn--fiqs8s": "xn--fiqs8s",
		"Example.COM.":      "com", "unlisted": "unlisted", "a.unlisted": "unlisted",
		"my.vercel.app": "vercel.app", "x.s3.amazonaws.com": "s3.amazonaws.com",
	} {
		if got := PublicSuffix(host); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}

// A secret's wildcard host is refused when it covers a public suffix or a name the list has a rule under.
func TestAWildcardOverAnyPublicSuffixIsRefused(t *testing.T) {
	for host, want := range map[string]string{
		"*.supabase.co": "supabase.co", "*.r2.dev": "r2.dev", "*.co.uk": "co.uk", "*.github.io": "github.io",
		"*.execute-api.us-east-1.amazonaws.com": "execute-api.us-east-1.amazonaws.com",
		"*.compute.amazonaws.com":               "*.compute.amazonaws.com",
		"*.us-east-1.compute.amazonaws.com":     "us-east-1.compute.amazonaws.com",
		"*.foo.ck":                              "foo.ck",
		"*.kobe.jp":                             "*.kobe.jp",
		"*.example.com":                         "", "*.api.example.co.uk": "", "*.www.ck": "", "*.city.kobe.jp": "",
		"*.algolia.net": "", "*.myapp.vercel.app": "", "api.supabase.co": "", "supabase.co": "",
	} {
		if got := suffixUnder(host); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
		if WildcardOverPublicSuffix(host) != (want != "") || (NewHostProblem(host) == "") != (want == "") {
			t.Errorf("%s: %q", host, NewHostProblem(host))
		}
	}
	if suffixUnder("*.amazonaws.com") == "" {
		t.Error("*.amazonaws.com holds public suffixes")
	}
	if p := NewHostProblem("*.compute.amazonaws.com"); p != `"*.compute.amazonaws.com" covers every site under public suffixes `+
		`such as *.compute.amazonaws.com, which anyone can own: bind the exact host names` {
		t.Errorf("%s", p)
	}
	if p := NewHostProblem("*.supabase.co"); p != `"*.supabase.co" covers every site under the public suffix supabase.co, `+
		`which anyone can own: bind the exact host names` {
		t.Errorf("%s", p)
	}
}

func TestPunycode(t *testing.T) {
	for in, want := range map[string]string{
		"bücher": "bcher-kva", "münchen": "mnchen-3ya", "公司": "55qx5d", "中国": "fiqs8s", "食狮": "85x722f",
	} {
		if got := punycode([]rune(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	if got := asciiName("公司.cn"); got != "xn--55qx5d.cn" {
		t.Errorf("asciiName: %q", got)
	}
}

func BenchmarkParseSuffixList(b *testing.B) {
	for b.Loop() {
		parseSuffixList(suffixList)
	}
}
