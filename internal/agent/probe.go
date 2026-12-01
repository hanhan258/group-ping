package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"github.com/hanhan258/group-ping/internal/netutil"
	"github.com/hanhan258/group-ping/internal/protocol"
)

type emitFunc func(v any)

// runTask executes a sanitized task, emitting Result messages and a final Done.
func runTask(ctx context.Context, t protocol.Task, emit emitFunc) {
	t.Sanitize()
	done := protocol.Done{Type: protocol.TypeDone, ID: t.ID}

	target, err := netutil.NormalizeTarget(t.Target)
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}
	ip, err := netutil.Resolve(ctx, target, t.IPVersion)
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}
	done.IP = ip.String()

	var probe func(context.Context) (float64, int, error)
	switch t.Kind {
	case protocol.KindPing:
		probe = func(ctx context.Context) (float64, int, error) { return icmpOnce(ip, t.TimeoutMs) }
	case protocol.KindTCPing:
		probe = func(ctx context.Context) (float64, int, error) { return tcpOnce(ctx, ip, t.Port, t.TimeoutMs) }
	default:
		done.Error = "不支持的任务类型"
		emit(done)
		return
	}

	var rtts []float64
	for seq := 1; seq <= t.Count; seq++ {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		rtt, ttl, perr := probe(ctx)
		r := protocol.Result{Type: protocol.TypeResult, ID: t.ID, Seq: seq, IP: done.IP}
		done.Sent++
		switch {
		case errors.Is(perr, errTimeout):
			r.Timeout = true
		case perr != nil:
			r.Error = perr.Error()
		default:
			r.RTT = round2(rtt)
			r.TTL = ttl
			rtts = append(rtts, rtt)
			done.Recv++
		}
		emit(r)
		if r.Error != "" && done.Recv == 0 && seq == 1 && isFatal(perr) {
			done.Error = perr.Error()
			break
		}
		if seq < t.Count {
			wait := time.Duration(t.IntervalMs)*time.Millisecond - time.Since(start)
			if wait > 0 {
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
		}
	}
	fillStats(&done, rtts)
	emit(done)
}

var errTimeout = errors.New("timeout")

type fatalError struct{ error }

func isFatal(err error) bool {
	var f fatalError
	return errors.As(err, &f)
}

func privileged() bool {
	if runtime.GOOS == "windows" {
		return true
	}
	return os.Geteuid() == 0
}

// icmpProbing uses pro-bing (raw / unprivileged ICMP sockets).
func icmpProbing(ip netip.Addr, timeoutMs int) (float64, int, error) {
	p := probing.New(ip.String())
	if err := p.Resolve(); err != nil {
		return 0, 0, fatalError{err}
	}
	p.Count = 1
	p.Timeout = time.Duration(timeoutMs) * time.Millisecond
	p.SetPrivileged(privileged())
	var rtt time.Duration
	var ttl int
	got := false
	p.OnRecv = func(pkt *probing.Packet) {
		if !got {
			rtt, ttl, got = pkt.Rtt, pkt.TTL, true
		}
	}
	if err := p.Run(); err != nil {
		return 0, 0, fatalError{fmt.Errorf("ICMP 失败: %v", err)}
	}
	if !got {
		return 0, 0, errTimeout
	}
	return float64(rtt.Microseconds()) / 1000, ttl, nil
}

func tcpOnce(ctx context.Context, ip netip.Addr, port, timeoutMs int) (float64, int, error) {
	d := net.Dialer{Timeout: time.Duration(timeoutMs) * time.Millisecond}
	start := time.Now()
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	elapsed := time.Since(start)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return 0, 0, errTimeout
		}
		return 0, 0, errors.New("连接被拒绝或不可达")
	}
	_ = c.Close()
	return float64(elapsed.Microseconds()) / 1000, 0, nil
}

func fillStats(d *protocol.Done, rtts []float64) {
	if d.Sent > 0 {
		d.Loss = round2(float64(d.Sent-d.Recv) / float64(d.Sent) * 100)
	}
	if len(rtts) == 0 {
		return
	}
	min, max, sum := math.MaxFloat64, 0.0, 0.0
	for _, v := range rtts {
		sum += v
		min = math.Min(min, v)
		max = math.Max(max, v)
	}
	avg := sum / float64(len(rtts))
	var sq float64
	for _, v := range rtts {
		sq += (v - avg) * (v - avg)
	}
	d.Min, d.Max, d.Avg = round2(min), round2(max), round2(avg)
	d.StdDev = round2(math.Sqrt(sq / float64(len(rtts))))
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// hasIPv6 checks whether the host has a global IPv6 route.
func hasIPv6() bool {
	c, err := net.DialTimeout("udp6", "[2001:4860:4860::8888]:53", 2*time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		ip, _ := netip.AddrFromSlice(a.IP)
		return netutil.IsPublicIP(ip)
	}
	return false
}
