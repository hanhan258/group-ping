//go:build !windows

package agent

import "net/netip"

func icmpOnce(ip netip.Addr, timeoutMs int) (float64, int, error) {
	return icmpProbing(ip, timeoutMs)
}
