package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"github.com/hanhan258/group-ping/internal/netutil"
	"github.com/hanhan258/group-ping/internal/protocol"
)

type EmitFunc func(v any)

// RunTask executes a sanitized task, emitting Result messages and a final Done.
func RunTask(ctx context.Context, t protocol.Task, emit EmitFunc) {
	t.Sanitize()
	switch t.Kind {
	case protocol.KindHTTP:
		runHTTP(ctx, t, emit)
		return
	case protocol.KindDNS:
		runDNS(ctx, t, emit)
		return
	case protocol.KindTrace:
		runTrace(ctx, t, emit)
		return
	}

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
	maxSeq := t.Count
	if t.Continuous {
		maxSeq = 1800
	}
	for seq := 1; seq <= maxSeq; seq++ {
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
		if seq < maxSeq {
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

func runHTTP(ctx context.Context, t protocol.Task, emit EmitFunc) {
	done := protocol.Done{Type: protocol.TypeDone, ID: t.ID}
	rawURL, _, err := netutil.NormalizeHTTPTarget(t.Target)
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}

	var rtts []float64
	maxSeq := t.Count
	if t.Continuous {
		maxSeq = 1800
	}
	for seq := 1; seq <= maxSeq; seq++ {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		res := httpOnce(ctx, rawURL, t.IPVersion, t.TimeoutMs)
		res.Type = protocol.TypeResult
		res.ID = t.ID
		res.Seq = seq
		done.Sent++
		if res.IP != "" {
			done.IP = res.IP
		}
		if res.Error == "" && !res.Timeout {
			rtts = append(rtts, res.RTT)
			done.Recv++
			done.HTTPStatus = res.HTTPStatus
			done.Detail = res.Detail
		}
		emit(res)
		if seq < maxSeq {
			wait := time.Duration(t.IntervalMs)*time.Millisecond - time.Since(start)
			if wait > 0 {
				select {
				case <-ctx.Done():
				case <-time.After(wait):
				}
			}
		}
	}
	if done.Recv == 0 && done.Error == "" {
		done.Error = "HTTP 请求失败或超时"
	}
	fillStats(&done, rtts)
	emit(done)
}

func httpOnce(ctx context.Context, rawURL string, ipVersion, timeoutMs int) protocol.Result {
	var res protocol.Result
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	var resolvedIP string
	var dnsDur, connDur, tlsDur, ttfbDur time.Duration
	var connStart, tlsStart, reqStart time.Time

	dialer := &net.Dialer{Timeout: time.Duration(timeoutMs) * time.Millisecond}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ds := time.Now()
			ip, err := netutil.Resolve(dctx, host, ipVersion)
			dnsDur = time.Since(ds)
			if err != nil {
				return nil, err
			}
			resolvedIP = ip.String()
			return dialer.DialContext(dctx, "tcp", net.JoinHostPort(ip.String(), port))
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: false},
	}
	defer tr.CloseIdleConnections()

	trace := &httptrace.ClientTrace{
		ConnectStart:         func(_, _ string) { connStart = time.Now() },
		ConnectDone:          func(_, _ string, _ error) { if !connStart.IsZero() { connDur = time.Since(connStart) } },
		TLSHandshakeStart:    func() { tlsStart = time.Now() },
		TLSHandshakeDone:     func(_ tls.ConnectionState, _ error) { if !tlsStart.IsZero() { tlsDur = time.Since(tlsStart) } },
		GotFirstResponseByte: func() { ttfbDur = time.Since(reqStart) },
	}

	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(reqCtx, trace), http.MethodGet, rawURL, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("User-Agent", "group-ping/1.0")

	cli := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	reqStart = time.Now()
	resp, err := cli.Do(req)
	res.IP = resolvedIP
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || reqCtx.Err() == context.DeadlineExceeded {
			res.Timeout = true
			return res
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			res.Timeout = true
			return res
		}
		res.Error = err.Error()
		return res
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 256<<10))
	_ = resp.Body.Close()

	total := time.Since(reqStart)
	res.HTTPStatus = resp.StatusCode
	if ttfbDur > 0 {
		res.RTT = round2(float64(ttfbDur.Microseconds()) / 1000)
	} else {
		res.RTT = round2(float64(total.Microseconds()) / 1000)
	}
	parts := []string{fmt.Sprintf("HTTP %d", resp.StatusCode)}
	if dnsDur > 0 {
		parts = append(parts, fmt.Sprintf("DNS %.0fms", float64(dnsDur.Microseconds())/1000))
	}
	if connDur > 0 {
		parts = append(parts, fmt.Sprintf("TCP %.0fms", float64(connDur.Microseconds())/1000))
	}
	if tlsDur > 0 {
		parts = append(parts, fmt.Sprintf("TLS %.0fms", float64(tlsDur.Microseconds())/1000))
	}
	parts = append(parts, fmt.Sprintf("总计 %.0fms", float64(total.Microseconds())/1000))
	res.Detail = strings.Join(parts, " · ")
	return res
}

func runDNS(ctx context.Context, t protocol.Task, emit EmitFunc) {
	done := protocol.Done{Type: protocol.TypeDone, ID: t.ID}
	target, err := netutil.NormalizeTarget(t.Target)
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}
	if _, err := netip.ParseAddr(target); err == nil {
		done.Error = "DNS 解析测试请输入域名"
		emit(done)
		return
	}

	dctx, cancel := context.WithTimeout(ctx, time.Duration(t.TimeoutMs)*time.Millisecond)
	defer cancel()

	network := "ip"
	switch t.IPVersion {
	case 4:
		network = "ip4"
	case 6:
		network = "ip6"
	}

	start := time.Now()
	addrs, err := net.DefaultResolver.LookupNetIP(dctx, network, target)
	elapsed := float64(time.Since(start).Microseconds()) / 1000
	cname, _ := net.DefaultResolver.LookupCNAME(dctx, target)
	cname = strings.TrimSuffix(cname, ".")

	res := protocol.Result{Type: protocol.TypeResult, ID: t.ID, Seq: 1}
	done.Sent = 1
	if err != nil || len(addrs) == 0 {
		if errors.Is(err, context.DeadlineExceeded) {
			res.Timeout = true
			done.Error = "DNS 查询超时"
		} else {
			msg := "无法解析"
			if err != nil {
				msg = err.Error()
			}
			res.Error = msg
			done.Error = msg
		}
		emit(res)
		fillStats(&done, nil)
		emit(done)
		return
	}

	var recs []string
	for _, a := range addrs {
		recs = append(recs, a.Unmap().String())
	}
	detail := strings.Join(recs, ", ")
	if cname != "" && !strings.EqualFold(cname, target) {
		detail = "CNAME " + cname + " → " + detail
	}

	res.IP = recs[0]
	res.RTT = round2(elapsed)
	res.DNSRecords = recs
	res.Detail = detail

	done.IP = recs[0]
	done.Recv = 1
	done.DNSRecords = recs
	done.Detail = detail
	emit(res)
	fillStats(&done, []float64{elapsed})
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

// HasIPv6 checks whether the host has a global IPv6 route.
func HasIPv6() bool {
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
