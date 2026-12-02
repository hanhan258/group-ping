// Package netutil contains target validation helpers shared by server and agent.
package netutil

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.88.99.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"::/128",
	"::1/128",
	"::ffff:0:0/96",
	"64:ff9b:1::/48",
	"100::/64",
	"2001:db8::/32",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
)

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(ss))
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// IsPublicIP reports whether ip is a globally routable unicast address.
func IsPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var hostnameRe = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9\-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}\.?$`)

var (
	ErrEmpty     = errors.New("目标不能为空")
	ErrInvalid   = errors.New("目标格式不正确")
	ErrForbidden = errors.New("不允许探测内网或保留地址")
	ErrNoAddress = errors.New("域名无法解析")
)

// NormalizeTarget validates syntax and returns a cleaned target (IP or hostname).
func NormalizeTarget(t string) (string, error) {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "[")
	t = strings.TrimSuffix(t, "]")
	if t == "" {
		return "", ErrEmpty
	}
	if len(t) > 253 {
		return "", ErrInvalid
	}
	if ip, err := netip.ParseAddr(t); err == nil {
		if ip.Zone() != "" || !IsPublicIP(ip) {
			return "", ErrForbidden
		}
		return ip.String(), nil
	}
	if !hostnameRe.MatchString(t) {
		return "", ErrInvalid
	}
	low := strings.ToLower(strings.TrimSuffix(t, "."))
	if low == "localhost" || strings.HasSuffix(low, ".localhost") || strings.HasSuffix(low, ".local") || strings.HasSuffix(low, ".internal") {
		return "", ErrForbidden
	}
	return low, nil
}

// NormalizeHTTPTarget validates an HTTP/HTTPS URL (adding https:// if scheme is omitted)
// and returns the normalized URL and validated host.
func NormalizeHTTPTarget(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ErrEmpty
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", ErrInvalid
	}
	host, err := NormalizeTarget(u.Hostname())
	if err != nil {
		return "", "", err
	}
	if p := u.Port(); p != "" {
		if _, err := net.LookupPort("tcp", p); err != nil {
			return "", "", ErrInvalid
		}
	}
	return u.String(), host, nil
}

var fakeIPPrefixes = mustPrefixes(
	"198.18.0.0/15",
	"127.255.0.0/16",
)

func isFakeIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range fakeIPPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var dohClient = &http.Client{Timeout: 4 * time.Second}

func lookupPublicDNS(ctx context.Context, network, target string) ([]netip.Addr, error) {
	// Use DoH via direct IP so local TUN UDP/53 Fake-IP hijackers cannot intercept it.
	qType := "A"
	if network == "ip6" {
		qType = "AAAA"
	}
	for _, base := range []string{"https://223.5.5.5/resolve", "https://1.1.1.1/dns-query"} {
		u := base + "?name=" + url.QueryEscape(target) + "&type=" + qType
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Accept", "application/dns-json")
		resp, err := dohClient.Do(req)
		if err != nil {
			continue
		}
		var out struct {
			Answer []struct {
				Data string `json:"data"`
			} `json:"Answer"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		var addrs []netip.Addr
		for _, ans := range out.Answer {
			if a, err := netip.ParseAddr(strings.TrimSpace(ans.Data)); err == nil && IsPublicIP(a) {
				addrs = append(addrs, a.Unmap())
			}
		}
		if len(addrs) > 0 {
			return addrs, nil
		}
	}
	return nil, ErrNoAddress
}

// Resolve resolves target to a single public IP. ipVersion: 0 auto (prefer v4), 4 or 6.
func Resolve(ctx context.Context, target string, ipVersion int) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(target); err == nil {
		if !IsPublicIP(ip) {
			return netip.Addr{}, ErrForbidden
		}
		if (ipVersion == 4 && !ip.Unmap().Is4()) || (ipVersion == 6 && ip.Unmap().Is4()) {
			return netip.Addr{}, errors.New("IP 版本与目标不匹配")
		}
		return ip.Unmap(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	network := "ip"
	switch ipVersion {
	case 4:
		network = "ip4"
	case 6:
		network = "ip6"
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, network, target)
	if err != nil || len(addrs) == 0 {
		return netip.Addr{}, ErrNoAddress
	}
	// If local proxy Fake-IP DNS intercepted the domain, fall back to public DNS.
	allFake := true
	for _, a := range addrs {
		if !isFakeIP(a) {
			allFake = false
			break
		}
	}
	if allFake {
		if pub, perr := lookupPublicDNS(ctx, network, target); perr == nil && len(pub) > 0 {
			addrs = pub
		}
	}
	var v6 netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if !IsPublicIP(a) {
			return netip.Addr{}, ErrForbidden
		}
		if a.Is4() {
			return a, nil
		}
		if !v6.IsValid() {
			v6 = a
		}
	}
	return v6, nil
}
