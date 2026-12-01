package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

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
	RatePerMin int
}

// Server wires everything together.
type Server struct {
	cfg        Config
	store      *Store
	hub        *Hub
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
	s := &Server{
		cfg: cfg, store: st, hub: NewHub(), limiter: newRateLimiter(cfg.RatePerMin),
		static: static, installTpl: installTpl,
	}
	s.adminToken = st.AdminToken(cfg.AdminToken)
	return s, nil
}

func (s *Server) AdminToken() string { return s.adminToken }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// public
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/nodes", s.handlePublicNodes)
	mux.HandleFunc("GET /api/measure", s.handleMeasure)
	mux.HandleFunc("GET /install.sh", s.handleInstallScript)
	mux.HandleFunc("GET /download/{file}", s.handleDownload)
	// agent
	mux.HandleFunc("POST /api/agent/register", s.handleRegister)
	mux.HandleFunc("GET /api/agent/ws", s.handleAgentWS)
	// admin
	mux.HandleFunc("GET /api/admin/nodes", s.admin(s.handleAdminNodes))
	mux.HandleFunc("PATCH /api/admin/nodes/{id}", s.admin(s.handleAdminUpdateNode))
	mux.HandleFunc("DELETE /api/admin/nodes/{id}", s.admin(s.handleAdminDeleteNode))
	mux.HandleFunc("GET /api/admin/tokens", s.admin(s.handleAdminTokens))
	mux.HandleFunc("POST /api/admin/tokens", s.admin(s.handleAdminCreateToken))
	mux.HandleFunc("DELETE /api/admin/tokens/{id}", s.admin(s.handleAdminDeleteToken))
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
	Online      bool     `json:"online"`
	Tags        []string `json:"tags"`
}

func (s *Server) toPublic(n Node) publicNode {
	return publicNode{
		ID: n.ID, Name: n.Name, Country: n.Country, CountryCode: n.CountryCode, Region: n.Region,
		City: n.City, ISP: n.ISP, ASN: n.ASN, Lat: n.Lat, Lon: n.Lon, IPv6: n.IPv6,
		Online: s.hub.IsOnline(n.ID), Tags: n.Tags,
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
	target, err := netutil.NormalizeTarget(q.Get("target"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	kind := q.Get("kind")
	if kind != protocol.KindTCPing {
		kind = protocol.KindPing
	}
	count, _ := strconv.Atoi(q.Get("count"))
	port, _ := strconv.Atoi(q.Get("port"))
	ipv, _ := strconv.Atoi(q.Get("ipv"))
	task := protocol.Task{Kind: kind, Target: target, Count: count, Port: port, IPVersion: ipv, IntervalMs: 1000}
	task.Sanitize()

	// server-side validation of resolved address (agents re-check locally)
	ctx := r.Context()
	resolved, err := netutil.Resolve(ctx, target, task.IPVersion)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	needV6 := task.IPVersion == 6 || resolved.Is6()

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
		"id": mid, "target": target, "resolved": resolved.String(), "kind": kind,
		"count": task.Count, "port": task.Port, "nodes": nodes,
	})

	events := make(chan Event, len(nodes)*(task.Count+4))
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
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	for pending > 0 {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			send("end", map[string]any{"id": mid, "timeout": true})
			return
		case ev := <-events:
			switch ev.Type {
			case protocol.TypeResult:
				send("result", resultEvent{NodeID: ev.NodeID, Result: *ev.Result})
			case protocol.TypeDone:
				send("done", doneEvent{NodeID: ev.NodeID, Done: *ev.Done})
				pending--
			}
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
	s.store.UpdateNode(node.ID, func(n *Node) { n.LastSeen = time.Now() })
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
		n.GeoIP = ip
		n.Country, n.CountryCode, n.Region, n.City = g.Country, g.CountryCode, g.RegionName, g.City
		n.Lat, n.Lon, n.ISP, n.ASN = g.Lat, g.Lon, isp, asn
		if n.NameAuto {
			n.Name = fmt.Sprintf("%s%02d", prefix, seq)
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
	if !n.Enabled {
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
