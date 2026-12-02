package agent

import (
	"bufio"
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/hanhan258/group-ping/internal/netutil"
	"github.com/hanhan258/group-ping/internal/protocol"
)

var (
	hopLineRe = regexp.MustCompile(`^\s*(\d{1,2})\s+(.*)$`)
	rttMsRe   = regexp.MustCompile(`(?:<\s*)?(\d+(?:\.\d+)?)\s*ms`)
	ipTokenRe = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}|[0-9a-fA-F:]{2,39}`)
)

func runTrace(ctx context.Context, t protocol.Task, emit EmitFunc) {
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

	cmd, err := buildTraceCmd(ctx, ip)
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		done.Error = err.Error()
		emit(done)
		return
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		done.Error = fmt.Sprintf("启动路由追踪失败: %v", err)
		emit(done)
		return
	}

	var hops []protocol.Hop
	var lastRTT float64
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		hop, ok := parseTraceLine(scanner.Text())
		if !ok {
			continue
		}
		hops = append(hops, hop)
		done.Sent++
		if !hop.Loss {
			done.Recv++
			lastRTT = hop.RTT
		}
		hCopy := hop
		emit(protocol.Result{
			Type:    protocol.TypeResult,
			ID:      t.ID,
			Seq:     hop.TTL,
			IP:      done.IP,
			RTT:     hop.RTT,
			TTL:     hop.TTL,
			Hop:     &hCopy,
			Timeout: hop.Loss,
		})
	}
	_ = cmd.Wait()

	done.Hops = hops
	if len(hops) == 0 && done.Error == "" {
		done.Error = "未获取到路由跳数"
	} else {
		done.Detail = fmt.Sprintf("%d 跳", len(hops))
		if lastRTT > 0 {
			done.Min, done.Avg, done.Max = lastRTT, lastRTT, lastRTT
		}
	}
	emit(done)
}

func buildTraceCmd(ctx context.Context, ip netip.Addr) (*exec.Cmd, error) {
	ipStr := ip.String() // strictly validated netip.Addr, never shell-expanded
	if runtime.GOOS == "windows" {
		args := []string{"-d", "-h", "24", "-w", "1500"}
		if ip.Is6() {
			args = append(args, "-6")
		} else {
			args = append(args, "-4")
		}
		args = append(args, ipStr)
		return exec.CommandContext(ctx, "tracert", args...), nil
	}
	if p, err := exec.LookPath("traceroute"); err == nil {
		args := []string{"-n", "-q", "2", "-w", "2", "-m", "24"}
		if ip.Is6() {
			args = append(args, "-6")
		}
		args = append(args, ipStr)
		return exec.CommandContext(ctx, p, args...), nil
	}
	if p, err := exec.LookPath("tracepath"); err == nil {
		args := []string{"-n", "-m", "24"}
		if ip.Is6() {
			args = append(args, "-6")
		} else {
			args = append(args, "-4")
		}
		args = append(args, ipStr)
		return exec.CommandContext(ctx, p, args...), nil
	}
	return nil, fmt.Errorf("未找到 traceroute 或 tracepath 命令")
}

func parseTraceLine(line string) (protocol.Hop, bool) {
	line = strings.TrimSpace(line)
	m := hopLineRe.FindStringSubmatch(line)
	if m == nil {
		return protocol.Hop{}, false
	}
	ttl, err := strconv.Atoi(m[1])
	if err != nil || ttl < 1 || ttl > 64 {
		return protocol.Hop{}, false
	}
	rest := m[2]

	// Extract valid IP address if present
	hopIP := ""
	for _, cand := range ipTokenRe.FindAllString(rest, -1) {
		if a, err := netip.ParseAddr(cand); err == nil {
			hopIP = a.Unmap().String()
			break
		}
	}

	// Extract average RTT across probes on this hop
	var rtts []float64
	for _, rm := range rttMsRe.FindAllStringSubmatch(rest, -1) {
		if v, err := strconv.ParseFloat(rm[1], 64); err == nil {
			rtts = append(rtts, v)
		}
	}

	if hopIP == "" && len(rtts) == 0 {
		if strings.Contains(rest, "*") || strings.Contains(rest, "请求超时") || strings.Contains(strings.ToLower(rest), "timed out") || strings.Contains(rest, "no reply") {
			return protocol.Hop{TTL: ttl, Loss: true}, true
		}
		return protocol.Hop{}, false
	}

	avg := 0.0
	if len(rtts) > 0 {
		sum := 0.0
		for _, v := range rtts {
			sum += v
		}
		avg = round2(sum / float64(len(rtts)))
	}
	return protocol.Hop{TTL: ttl, IP: hopIP, RTT: avg, Loss: hopIP == ""}, true
}
