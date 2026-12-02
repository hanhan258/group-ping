package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/hanhan258/group-ping/internal/agent"
	"github.com/hanhan258/group-ping/internal/netutil"
	"github.com/hanhan258/group-ping/internal/protocol"
	"github.com/hanhan258/group-ping/internal/version"
)

// Config holds server settings.
type Config struct {
	Listen     string
	PublicURL  string
	AdminToken string
	DataDir    string
	DistDir    string
	TrustProxy bool
	Geo        bool
	LocalNode  bool
	RatePerMin int
}

// Server wires everything together.
type Server struct {
	cfg        Config
	store      *Store
	hub        *Hub
	alerter    *alerter
	limiter    *rateLimiter
	adminToken string
	static     fs.FS
	installTpl []byte
}

func New(cfg Config, static fs.FS, installTpl []byte) (*Server, error) {
	st, err := OpenStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	hub := NewHub()
	s := &Server{
		cfg: cfg, store: st, hub: hub, alerter: newAlerter(st, hub),
		limiter: newRateLimiter(cfg.RatePerMin), static: static, installTpl: installTpl,
	}
	s.adminToken = st.AdminToken(cfg.AdminToken)

	if cfg.LocalNode {
		host, _ := os.Hostname()
		ln := st.EnsureLocalNode(host, runtime.GOOS, runtime.GOARCH, version.Version, agent.HasIPv6())
		hub.SetLocal(ln.ID, ln.Enabled)
		log.Printf("已启用内置本机节点: %s (%s)", ln.Name, ln.ID)
		if cfg.Geo {
			go s.refreshGeo(ln.ID, "")
		}
	}
	return s, nil
}

func (s *Server) AdminToken() string { return s.adminToken }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// public
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/nodes", s.handlePublicNodes)
	mux.HandleFunc("GET /api/measure", s.handleMeasure)
	mux.HandleFunc("POST /api/share", s.handleCreateShare)
	mux.HandleFunc("GET /api/share/{id}", s.handleGetShare)
	mux.HandleFunc("GET /r/{id}", s.handleRedirectShare)
	mux.HandleFunc("GET /install.sh", s.handleInstallScript)
	mux.HandleFunc("GET /download/{file}", s.handleDownload)
	// agent
	mux.HandleFunc("POST /api/agent/register", s.handleRegister)
	mux.HandleFunc("GET /api/agent/ws", s.handleAgentWS)
	// admin
	mux.HandleFunc("GET /api/admin/nodes", s.admin(s.handleAdminNodes))
	mux.HandleFunc("PATCH /api/admin/nodes/{id}", s.admin(s.handleAdminUpdateNode))
	mux.HandleFunc("DELETE /api/admin/nodes/{id}", s.admin(s.handleAdminDeleteNode))
	mux.HandleFunc("POST /api/admin/nodes/{id}/upgrade", s.admin(s.handleAdminUpgradeNode))
	mux.HandleFunc("POST /api/admin/upgrade-all", s.admin(s.handleAdminUpgradeAll))
	mux.HandleFunc("GET /api/admin/tokens", s.admin(s.handleAdminTokens))
	mux.HandleFunc("POST /api/admin/tokens", s.admin(s.handleAdminCreateToken))
	mux.HandleFunc("DELETE /api/admin/tokens/{id}", s.admin(s.handleAdminDeleteToken))
	mux.HandleFunc("GET /api/admin/alerts", s.admin(s.handleAdminGetAlerts))
	mux.HandleFunc("PUT /api/admin/alerts", s.admin(s.handleAdminSetAlerts))
	mux.HandleFunc("POST /api/admin/alerts/test", s.admin(s.handleAdminTestAlert))
	// static
	mux.Handle("GET /", http.FileServerFS(s.static))
	return logRequests(mux)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h.ServeHTTP(w, r)
	})
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			return strings.TrimSpace(strings.Split(xff, ",")[0])
		}
		if xr := r.Header.Get("X-Real-IP"); xr != "" {
			return strings.TrimSpace(xr)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) publicURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if s.cfg.TrustProxy {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
			scheme = p
		}
	}
	return scheme + "://" + r.Host
}

func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.adminToken)) != 1 {
			writeErr(w, http.StatusUnauthorized, "管理令牌错误")
			return
		}
		next(w, r)
	}
}

// ---------- views ----------

type publicNode struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Country     string   `json:"country"`
	CountryCode string   `json:"country_code"`
	Region      string   `json:"region"`
	City        string   `json:"city"`
	ISP         string   `json:"isp"`
	ASN         string   `json:"asn"`
	Lat         float64  `json:"lat"`
	Lon         float64  `json:"lon"`
	IPv6        bool     `json:"ipv6"`
	BuiltIn     bool     `json:"built_in,omitempty"`
	Online      bool     `json:"online"`
	Tags        []string `json:"tags"`
}

func (s *Server) toPublic(n Node) publicNode {
	return publicNode{
		ID: n.ID, Name: n.Name, Country: n.Country, CountryCode: n.CountryCode, Region: n.Region,
		City: n.City, ISP: n.ISP, ASN: n.ASN, Lat: n.Lat, Lon: n.Lon, IPv6: n.IPv6,
		BuiltIn: n.BuiltIn, Online: s.hub.IsOnline(n.ID), Tags: n.Tags,
	}
}

type adminNode struct {
	Node
	SecretHash string `json:"secret_hash,omitempty"`
	Online     bool   `json:"online"`
}

// ---------- public handlers ----------

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"version": version.Version, "public_url": s.publicURL(r),
		"online": s.hub.OnlineCount(), "max_count": protocol.MaxCount,
	})
}

func (s *Server) handlePublicNodes(w http.ResponseWriter, r *http.Request) {
	out := []publicNode{}
	for _, n := range s.store.ListNodes() {
		if n.Enabled {
			out = append(out, s.toPublic(n))
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	body := strings.ReplaceAll(string(s.installTpl), "\r\n", "\n")
	body = strings.ReplaceAll(body, "__GP_SERVER__", s.publicURL(r))
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !strings.HasPrefix(name, "group-ping-agent-") || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(s.cfg.DistDir, name)
	if _, err := os.Stat(p); err != nil {
		writeErr(w, 404, "未找到该平台的 Agent 二进制，请先在服务器上构建: "+name)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, p)
}

// handleMeasure starts a measurement and streams results via SSE.
func (s *Server) handleMeasure(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	switch kind {
	case protocol.KindTCPing, protocol.KindHTTP, protocol.KindDNS, protocol.KindTrace:
	default:
		kind = protocol.KindPing
	}

	count, _ := strconv.Atoi(q.Get("count"))
	port, _ := strconv.Atoi(q.Get("port"))
	ipv, _ := strconv.Atoi(q.Get("ipv"))
	continuous := q.Get("continuous") == "1" || q.Get("continuous") == "true"

	ctx := r.Context()
	rawTarget := q.Get("target")
	var target, resolvedStr string
	var needV6 bool

	switch kind {
	case protocol.KindHTTP:
		normURL, host, err := netutil.NormalizeHTTPTarget(rawTarget)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		target = normURL
		resolved, err := netutil.Resolve(ctx, host, ipv)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		resolvedStr = resolved.String()
		needV6 = ipv == 6 || resolved.Is6()
	case protocol.KindDNS:
		t, err := netutil.NormalizeTarget(rawTarget)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		if _, err := netip.ParseAddr(t); err == nil {
			writeErr(w, 400, "DNS 解析测试请输入域名")
			return
		}
		target = t
		needV6 = ipv == 6
	default:
		t, err := netutil.NormalizeTarget(rawTarget)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		target = t
		resolved, err := netutil.Resolve(ctx, target, ipv)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		resolvedStr = resolved.String()
		needV6 = ipv == 6 || resolved.Is6()
	}

	task := protocol.Task{Kind: kind, Target: target, Count: count, Continuous: continuous, Port: port, IPVersion: ipv, IntervalMs: 1000}
	task.Sanitize()

	if !s.limiter.Allow(s.clientIP(r)) {
		writeErr(w, 429, "请求过于频繁，请稍后再试")
		return
	}

	var want map[string]bool
	if ns := strings.TrimSpace(q.Get("nodes")); ns != "" {
		want = map[string]bool{}
		for _, id := range strings.Split(ns, ",") {
			want[strings.TrimSpace(id)] = true
		}
	}
	var nodes []publicNode
	for _, n := range s.store.ListNodes() {
		if !n.Enabled || !s.hub.IsOnline(n.ID) || (want != nil && !want[n.ID]) {
			continue
		}
		if needV6 && !n.IPv6 {
			continue
		}
		nodes = append(nodes, s.toPublic(n))
	}
	if len(nodes) == 0 {
		writeErr(w, 409, "没有可用的在线节点")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)

	send := func(event string, v any) {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, protocol.Marshal(v))
		flusher.Flush()
	}

	mid := randHex(6)
	send("start", map[string]any{
		"id": mid, "target": target, "resolved": resolvedStr, "kind": kind,
		"count": task.Count, "continuous": task.Continuous, "port": task.Port, "nodes": nodes,
	})

	// Non-blocking target IP geo lookup so the map & summary can show target location
	var targetGeoCh chan *geoInfo
	if s.cfg.Geo && resolvedStr != "" {
		targetGeoCh = make(chan *geoInfo, 1)
		go func(ip string) {
			gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if g, err := lookupGeo(gctx, ip); err == nil {
				targetGeoCh <- g
			}
		}(resolvedStr)
	}

	bufSize := len(nodes) * (task.Count + 4)
	if task.Continuous || task.Kind == protocol.KindTrace {
		bufSize = len(nodes) * 32
	}
	events := make(chan Event, bufSize)
	taskIDs := make([]string, 0, len(nodes))
	pending := 0
	for _, n := range nodes {
		t := task
		t.ID = mid + "." + n.ID
		if err := s.hub.Dispatch(ctx, n.ID, t, events); err != nil {
			send("done", doneEvent{NodeID: n.ID, Done: protocol.Done{ID: t.ID, Error: err.Error()}})
			continue
		}
		taskIDs = append(taskIDs, t.ID)
		pending++
	}
	defer func() {
		for _, id := range taskIDs {
			s.hub.Cancel(id)
		}
	}()

	deadline := time.Duration(task.Count)*time.Duration(task.IntervalMs+task.TimeoutMs)*time.Millisecond + 15*time.Second
	if task.Continuous {
		deadline = 30 * time.Minute
	} else if task.Kind == protocol.KindTrace {
		deadline = 90 * time.Second
	}
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	// Keepalive comment every 15s so Cloudflare / Nginx proxies never drop long SSE streams.
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for pending > 0 {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-timer.C:
			send("end", map[string]any{"id": mid, "timeout": true})
			return
		case g := <-targetGeoCh:
			targetGeoCh = nil
			send("target_geo", map[string]any{
				"ip": resolvedStr, "country": g.Country, "country_code": g.CountryCode,
				"region": g.RegionName, "city": g.City, "isp": shortISP(g.ISP, g.Org),
				"lat": g.Lat, "lon": g.Lon,
			})
		case ev := <-events:
			switch ev.Type {
			case protocol.TypeResult:
				if ev.Result.Hop != nil {
					s.enrichHop(ctx, ev.Result.Hop)
				}
				send("result", resultEvent{NodeID: ev.NodeID, Result: *ev.Result})
			case protocol.TypeDone:
				for i := range ev.Done.Hops {
					s.enrichHop(ctx, &ev.Done.Hops[i])
				}
				send("done", doneEvent{NodeID: ev.NodeID, Done: *ev.Done})
				pending--
			}
		}
	}
	if targetGeoCh != nil {
		select {
		case g := <-targetGeoCh:
			send("target_geo", map[string]any{
				"ip": resolvedStr, "country": g.Country, "country_code": g.CountryCode,
				"region": g.RegionName, "city": g.City, "isp": shortISP(g.ISP, g.Org),
				"lat": g.Lat, "lon": g.Lon,
			})
		default:
		}
	}
	send("end", map[string]any{"id": mid})
}

type resultEvent struct {
	NodeID string `json:"node_id"`
	protocol.Result
}

type doneEvent struct {
	NodeID string `json:"node_id"`
	protocol.Done
}

func (s *Server) enrichHop(ctx context.Context, h *protocol.Hop) {
	if h == nil || h.IP == "" || h.Geo != "" {
		return
	}
	addr, err := netip.ParseAddr(h.IP)
	if err != nil {
		return
	}
	if !netutil.IsPublicIP(addr) {
		h.Geo = "局域网 / 内网"
		return
	}
	if !s.cfg.Geo {
		return
	}
	gctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	g, err := lookupGeo(gctx, h.IP)
	if err != nil {
		return
	}
	if f := strings.Fields(g.AS); len(f) > 0 {
		h.ASN = f[0]
	}
	parts := []string{}
	for _, p := range []string{g.Country, g.City, shortISP(g.ISP, g.Org)} {
		if p != "" && (len(parts) == 0 || parts[len(parts)-1] != p) {
			parts = append(parts, p)
		}
	}
	h.Geo = strings.Join(parts, " · ")
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.Allow("share:" + s.clientIP(r)) {
		writeErr(w, 429, "操作过于频繁，请稍后再试")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxShareBytes+1))
	if err != nil || len(raw) > maxShareBytes {
		writeErr(w, 400, "分享数据过大")
		return
	}
	id, err := s.saveShare(raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"id": id, "url": s.publicURL(r) + "/r/" + id})
}

func (s *Server) handleGetShare(w http.ResponseWriter, r *http.Request) {
	raw, err := s.loadShare(r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "分享记录不存在或已过期")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}

func (s *Server) handleRedirectShare(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validShareID(id) {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/?share="+id, http.StatusFound)
}

// ---------- agent handlers ----------

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		Version  string `json:"version"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if !s.limiter.Allow("register:" + s.clientIP(r)) {
		writeErr(w, 429, "请求过于频繁")
		return
	}
	n, secret, err := s.store.RegisterNode(req.Token, req.Hostname, req.OS, req.Arch, req.Version)
	if err != nil {
		writeErr(w, 403, err.Error())
		return
	}
	log.Printf("新节点注册: %s (%s) from %s", n.Name, n.ID, s.clientIP(r))
	writeJSON(w, 200, map[string]string{"node_id": n.ID, "secret": secret})
}

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	id, secret, _ := strings.Cut(auth, ":")
	node, ok := s.store.AuthNode(id, secret)
	if !ok {
		writeErr(w, 401, "unauthorized")
		return
	}
	if !node.Enabled {
		writeErr(w, 403, "节点已禁用")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	remoteIP := s.clientIP(r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer conn.CloseNow()

	ac := &agentConn{nodeID: node.ID, conn: conn, cancel: cancel}
	log.Printf("节点上线: %s (%s) %s", node.Name, node.ID, remoteIP)
	s.alerter.OnOnline(*node)

	s.hub.serve(ctx, ac, func(h protocol.Hello) {
		updated, _ := s.store.UpdateNode(node.ID, func(n *Node) {
			n.Version, n.OS, n.Arch, n.IPv6 = h.Version, h.OS, h.Arch, h.IPv6
			if h.Hostname != "" && len(h.Hostname) <= 64 {
				n.Hostname = h.Hostname
			}
			n.IP = remoteIP
			n.LastSeen = time.Now()
		})
		if updated == nil {
			ac.cancel()
			return
		}
		wctx, c := context.WithTimeout(ctx, 5*time.Second)
		_ = conn.Write(wctx, websocket.MessageText, protocol.Marshal(protocol.Welcome{
			Type: protocol.TypeWelcome, NodeID: updated.ID, Name: updated.Name,
		}))
		c()
		if s.cfg.Geo && updated.GeoIP != remoteIP {
			go s.refreshGeo(updated.ID, remoteIP)
		}
	})
	if cur, ok := s.store.UpdateNode(node.ID, func(n *Node) { n.LastSeen = time.Now() }); ok {
		s.alerter.OnOffline(*cur)
	}
	log.Printf("节点离线: %s (%s)", node.Name, node.ID)
}

func (s *Server) refreshGeo(id, ip string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	g, err := lookupGeo(ctx, ip)
	if err != nil {
		log.Printf("geo lookup %s: %v", ip, err)
		return
	}
	resolvedIP := ip
	if resolvedIP == "" {
		resolvedIP = g.Query
	}
	asn := ""
	if f := strings.Fields(g.AS); len(f) > 0 {
		asn = f[0]
	}
	isp := shortISP(g.ISP, g.Org)
	city := g.City
	if city == "" {
		city = g.RegionName
	}
	prefix := fmt.Sprintf("%s-%s-%s-", g.CountryCode, city, isp)
	seq := s.store.CountNamePrefix(prefix, id) + 1
	s.store.UpdateNode(id, func(n *Node) {
		if resolvedIP != "" {
			n.GeoIP = resolvedIP
			if n.IP == "" || n.BuiltIn {
				n.IP = resolvedIP
			}
		}
		n.Country, n.CountryCode, n.Region, n.City = g.Country, g.CountryCode, g.RegionName, g.City
		n.Lat, n.Lon, n.ISP, n.ASN = g.Lat, g.Lon, isp, asn
		if n.NameAuto {
			if n.BuiltIn {
				n.Name = fmt.Sprintf("本机 · %s-%s", city, isp)
			} else {
				n.Name = fmt.Sprintf("%s%02d", prefix, seq)
			}
		}
	})
}

// ---------- admin handlers ----------

func (s *Server) handleAdminNodes(w http.ResponseWriter, r *http.Request) {
	out := []adminNode{}
	for _, n := range s.store.ListNodes() {
		out = append(out, adminNode{Node: n, Online: s.hub.IsOnline(n.ID)})
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleAdminUpdateNode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    *string   `json:"name"`
		Enabled *bool     `json:"enabled"`
		Tags    *[]string `json:"tags"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	n, ok := s.store.UpdateNode(r.PathValue("id"), func(n *Node) {
		if req.Name != nil {
			name := strings.TrimSpace(*req.Name)
			if name == "" {
				n.NameAuto = true
				n.GeoIP = "" // trigger re-naming on next connect
			} else {
				if len(name) > 64 {
					name = name[:64]
				}
				n.Name, n.NameAuto = name, false
			}
		}
		if req.Enabled != nil {
			n.Enabled = *req.Enabled
		}
		if req.Tags != nil {
			n.Tags = cleanTags(*req.Tags)
		}
	})
	if !ok {
		writeErr(w, 404, "节点不存在")
		return
	}
	if n.BuiltIn {
		s.hub.SetLocal(n.ID, n.Enabled)
	} else if !n.Enabled {
		s.hub.Kick(n.ID)
	}
	writeJSON(w, 200, adminNode{Node: *n, Online: s.hub.IsOnline(n.ID)})
}

func (s *Server) handleAdminDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.store.DeleteNode(id) {
		writeErr(w, 404, "节点不存在")
		return
	}
	s.hub.Kick(id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) agentBinaryInfo(osName, arch string) (string, string, error) {
	ext := ""
	if osName == "windows" {
		ext = ".exe"
	}
	name := fmt.Sprintf("group-ping-agent-%s-%s%s", osName, arch, ext)
	p := filepath.Join(s.cfg.DistDir, name)
	f, err := os.Open(p)
	if err != nil {
		return "", "", fmt.Errorf("未找到目标平台二进制: %s", name)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", "", err
	}
	return "/download/" + name, hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) handleAdminUpgradeNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.store.GetNode(id)
	if !ok {
		writeErr(w, 404, "节点不存在")
		return
	}
	if n.BuiltIn {
		writeErr(w, 400, "内置本机节点随服务端一起升级")
		return
	}
	if !s.hub.IsOnline(id) {
		writeErr(w, 409, "节点不在线")
		return
	}
	dlURL, sum, err := s.agentBinaryInfo(n.OS, n.Arch)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	u := protocol.Upgrade{Version: version.Version, URL: dlURL, SHA256: sum}
	if err := s.hub.SendUpgrade(r.Context(), id, u); err != nil {
		writeErr(w, 500, "下发升级指令失败: "+err.Error())
		return
	}
	log.Printf("已下发升级指令给 %s (%s) -> %s", n.Name, n.ID, dlURL)
	writeJSON(w, 200, map[string]any{"ok": true, "version": version.Version})
}

func (s *Server) handleAdminUpgradeAll(w http.ResponseWriter, r *http.Request) {
	sent, skipped := 0, 0
	for _, n := range s.store.ListNodes() {
		if n.BuiltIn || !s.hub.IsOnline(n.ID) {
			continue
		}
		dlURL, sum, err := s.agentBinaryInfo(n.OS, n.Arch)
		if err != nil {
			skipped++
			continue
		}
		if err := s.hub.SendUpgrade(r.Context(), n.ID, protocol.Upgrade{Version: version.Version, URL: dlURL, SHA256: sum}); err != nil {
			skipped++
			continue
		}
		sent++
	}
	writeJSON(w, 200, map[string]any{"sent": sent, "skipped": skipped, "version": version.Version})
}

func (s *Server) handleAdminTokens(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.store.ListTokens())
}

func (s *Server) handleAdminCreateToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type         string   `json:"type"`
		Note         string   `json:"note"`
		MaxUses      int      `json:"max_uses"`
		ExpiresHours int      `json:"expires_hours"`
		Tags         []string `json:"tags"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if len(req.Note) > 128 {
		req.Note = req.Note[:128]
	}
	t := s.store.CreateToken(req.Type, req.Note, req.MaxUses, time.Duration(req.ExpiresHours)*time.Hour, req.Tags)
	writeJSON(w, 200, t)
}

func (s *Server) handleAdminDeleteToken(w http.ResponseWriter, r *http.Request) {
	if !s.store.DeleteToken(r.PathValue("id")) {
		writeErr(w, 404, "令牌不存在")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleAdminGetAlerts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.store.GetAlertConfig())
}

func (s *Server) handleAdminSetAlerts(w http.ResponseWriter, r *http.Request) {
	var req AlertConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	req.WebhookURL = strings.TrimSpace(req.WebhookURL)
	saved := s.store.SetAlertConfig(req)
	writeJSON(w, 200, saved)
}

func (s *Server) handleAdminTestAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WebhookURL string `json:"webhook_url"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req)
	u := strings.TrimSpace(req.WebhookURL)
	if u == "" {
		u = s.store.GetAlertConfig().WebhookURL
	}
	if u == "" {
		writeErr(w, 400, "请先填写 Webhook URL")
		return
	}
	if err := sendWebhook(r.Context(), u, "test", "[Group Ping] 测试告警", "这是一条来自 Group Ping 的 Webhook 测试消息。"); err != nil {
		writeErr(w, 502, "发送失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
