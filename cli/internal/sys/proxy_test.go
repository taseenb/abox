package sys

import (
	"encoding/base64"
	"net/http"
	"net/netip"
	"testing"

	"github.com/taseenb/abox/cli/internal/secret"
	"github.com/taseenb/abox/cli/internal/testkey"
)

var (
	stripeHeld = testkey.Of("placeholder", "aaaa")
	stripeReal = testkey.Of("stripe", "real1")
)

func TestInjectHeadersReplacesOnlyTheGivenPlaceholders(t *testing.T) {
	stripe := Injection{Placeholder: stripeHeld, Value: secret.FromString(stripeReal)}
	twilio := Injection{Placeholder: "ABOXPHtwilio", Value: secret.FromString("tok_real2")}
	unused := Injection{Placeholder: "ABOXPHunused", Value: secret.FromString("never")}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+stripeHeld)
	h.Set("X-Api-Key", "k="+stripeHeld+";k2="+stripeHeld)
	h.Set("X-Other", "ABOXPHotherhost")
	h.Set("Origin", stripeHeld)
	h.Set("Idempotency-Key", stripeHeld)
	used := InjectHeaders(h, []Injection{stripe, unused})
	if h.Get("Origin") != stripeHeld || h.Get("Idempotency-Key") != stripeHeld {
		t.Errorf("a header that is not a credential's got the stripeReal: %v", h)
	}
	if h.Get("Authorization") != "Bearer "+stripeReal || h.Get("X-Api-Key") != "k="+stripeReal+";k2="+stripeReal ||
		h.Get("X-Other") != "ABOXPHotherhost" || len(used) != 1 || used[0] != 0 {
		t.Errorf("%v %v", h, used)
	}
	b := http.Header{}
	b.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("AC_sid:ABOXPHtwilio")))
	if used := InjectHeaders(b, []Injection{stripe, twilio}); len(used) != 1 || used[0] != 1 {
		t.Errorf("%v", used)
	}
	if got, _ := base64.StdEncoding.DecodeString(b.Get("Authorization")[6:]); string(got) != "AC_sid:tok_real2" {
		t.Errorf("%q", got)
	}
	same := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))
	c := http.Header{"Authorization": {same}}
	if InjectHeaders(c, []Injection{stripe}); c.Get("Authorization") != same {
		t.Error(c)
	}
}

func TestScrubHeadersPutsThePlaceholderBack(t *testing.T) {
	stripe := Injection{Placeholder: stripeHeld, Value: secret.FromString(stripeReal)}
	h := http.Header{"Access-Control-Allow-Origin": {stripeReal}, "X-Note": {"key " + stripeReal + " used", "other"}}
	ScrubHeaders(h, []Injection{stripe})
	if h.Get("Access-Control-Allow-Origin") != stripeHeld || h["X-Note"][0] != "key "+stripeHeld+" used" || h["X-Note"][1] != "other" {
		t.Errorf("%v", h)
	}
}

func TestTCPOwnerReadsTheKernelsTable(t *testing.T) {
	// 127.0.0.1:50000 -> 127.0.0.1:49382, uid 1002; the listening socket, uid 61000; an IPv6 mapped client, uid 1003
	tcp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:C0E6 00000000:0000 0A 00000000:00000000 00:00000000 00000000 61000        0 1 1 0000000000000000 100 0 0 10 0\n" +
		"   1: 0100007F:C350 0100007F:C0E6 01 00000000:00000000 00:00000000 00000000  1002        0 2 1 0000000000000000 20 4 30 10 -1\n"
	tcp6 := "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0000000000000000FFFF00000100007F:C351 0000000000000000FFFF00000100007F:C0E6 01 00000000:00000000 00:00000000 00000000  1003        0 3 1\n"
	server := netip.MustParseAddrPort("127.0.0.1:49382")
	if uid, ok := tcpOwnerIn([]byte(tcp), netip.MustParseAddrPort("127.0.0.1:50000"), server); !ok || uid != 1002 {
		t.Errorf("v4: %d %v", uid, ok)
	}
	if uid, ok := tcpOwnerIn([]byte(tcp6), netip.MustParseAddrPort("127.0.0.1:50001"), server); !ok || uid != 1003 {
		t.Errorf("v6 mapped: %d %v", uid, ok)
	}
	if _, ok := tcpOwnerIn([]byte(tcp), netip.MustParseAddrPort("127.0.0.1:50009"), server); ok {
		t.Error("found a socket that is not there")
	}
	if _, err := TCPOwner(OSFS{}, netip.MustParseAddrPort("127.0.0.1:1"), netip.MustParseAddrPort("127.0.0.1:2")); err == nil {
		t.Error("an owner for a socket that does not exist")
	}
}
