//go:build windows

package agent

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"syscall"
	"time"
	"unsafe"
)

// Windows: use IcmpSendEcho from iphlpapi.dll which does not require
// administrator privileges (raw sockets do).
var (
	iphlpapi         = syscall.NewLazyDLL("iphlpapi.dll")
	procIcmpCreate   = iphlpapi.NewProc("IcmpCreateFile")
	procIcmpClose    = iphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho = iphlpapi.NewProc("IcmpSendEcho")
	invalidHandle    = ^uintptr(0)
	icmpPayload      = []byte("group-ping-probe-0123456789abcdef")
	ipReqTimedOut    = uint32(11010)
	ipSuccess        = uint32(0)
)

// icmpEchoReply mirrors ICMP_ECHO_REPLY.
type icmpEchoReply struct {
	Address       uint32
	Status        uint32
	RoundTripTime uint32
	DataSize      uint16
	Reserved      uint16
	Data          uintptr
	Options       struct {
		TTL         uint8
		Tos         uint8
		Flags       uint8
		OptionsSize uint8
		OptionsData uintptr
	}
}

func icmpOnce(ip netip.Addr, timeoutMs int) (float64, int, error) {
	if !ip.Is4() {
		return icmpProbing(ip, timeoutMs) // IPv6 falls back to raw sockets
	}
	h, _, err := procIcmpCreate.Call()
	if h == invalidHandle || h == 0 {
		return 0, 0, fatalError{fmt.Errorf("IcmpCreateFile 失败: %v", err)}
	}
	defer procIcmpClose.Call(h)

	a := ip.As4()
	dst := binary.LittleEndian.Uint32(a[:]) // IPAddr is in network byte order in memory
	replySize := int(unsafe.Sizeof(icmpEchoReply{})) + len(icmpPayload) + 8 + 64
	buf := make([]byte, replySize)

	start := time.Now()
	n, _, _ := procIcmpSendEcho.Call(
		h, uintptr(dst),
		uintptr(unsafe.Pointer(&icmpPayload[0])), uintptr(len(icmpPayload)),
		0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(replySize),
		uintptr(timeoutMs),
	)
	elapsed := time.Since(start)
	if n == 0 {
		return 0, 0, errTimeout
	}
	reply := (*icmpEchoReply)(unsafe.Pointer(&buf[0]))
	switch reply.Status {
	case ipSuccess:
	case ipReqTimedOut:
		return 0, 0, errTimeout
	default:
		return 0, 0, fmt.Errorf("ICMP 状态码 %d（不可达）", reply.Status)
	}
	rtt := float64(elapsed.Microseconds()) / 1000
	// prefer the kernel value when our wall clock measurement is clearly larger
	if k := float64(reply.RoundTripTime); k > 0 && rtt > k+1 {
		rtt = k
	}
	return rtt, int(reply.Options.TTL), nil
}
