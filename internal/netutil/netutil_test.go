package netutil

import (
	"net/netip"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	cases := map[string]bool{
		"1.1.1.1": true, "8.8.8.8": true, "2606:4700:4700::1111": true,
		"10.0.0.1": false, "192.168.1.1": false, "127.0.0.1": false, "172.16.5.4": false,
		"100.64.1.1": false, "169.254.1.1": false, "224.0.0.1": false, "::1": false,
		"fe80::1": false, "fd00::1": false, "0.0.0.0": false, "::ffff:10.0.0.1": false,
	}
	for s, want := range cases {
		if got := IsPublicIP(netip.MustParseAddr(s)); got != want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestNormalizeTarget(t *testing.T) {
	ok := map[string]string{
		" 1.1.1.1 ": "1.1.1.1", "Example.COM": "example.com", "[2606:4700::1111]": "2606:4700::1111",
	}
	for in, want := range ok {
		got, err := NormalizeTarget(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", "localhost", "192.168.0.1", "a b", "foo.local", "http://x.com", "1.1.1.1;rm -rf"}
	for _, in := range bad {
		if _, err := NormalizeTarget(in); err == nil {
			t.Errorf("NormalizeTarget(%q) expected error", in)
		}
	}
}

func TestNormalizeHTTPTarget(t *testing.T) {
	u, host, err := NormalizeHTTPTarget("example.com/path?a=1")
	if err != nil || u != "https://example.com/path?a=1" || host != "example.com" {
		t.Fatalf("got %q %q %v", u, host, err)
	}
	u, host, err = NormalizeHTTPTarget("http://1.1.1.1:8080/test")
	if err != nil || u != "http://1.1.1.1:8080/test" || host != "1.1.1.1" {
		t.Fatalf("got %q %q %v", u, host, err)
	}
	for _, bad := range []string{"", "ftp://example.com", "http://127.0.0.1/", "https://192.168.1.1/"} {
		if _, _, err := NormalizeHTTPTarget(bad); err == nil {
			t.Errorf("NormalizeHTTPTarget(%q) expected error", bad)
		}
	}
}
