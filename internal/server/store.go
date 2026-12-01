package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Node is a registered probe agent.
type Node struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	NameAuto    bool      `json:"name_auto"`
	SecretHash  string    `json:"secret_hash"`
	Hostname    string    `json:"hostname"`
	OS          string    `json:"os"`
	Arch        string    `json:"arch"`
	Version     string    `json:"version"`
	IP          string    `json:"ip"`
	GeoIP       string    `json:"geo_ip"`
	Country     string    `json:"country"`
	CountryCode string    `json:"country_code"`
	Region      string    `json:"region"`
	City        string    `json:"city"`
	Lat         float64   `json:"lat"`
	Lon         float64   `json:"lon"`
	ISP         string    `json:"isp"`
	ASN         string    `json:"asn"`
	IPv6        bool      `json:"ipv6"`
	Enabled     bool      `json:"enabled"`
	BuiltIn     bool      `json:"built_in,omitempty"`
	Tags        []string  `json:"tags"`
	TokenID     string    `json:"token_id"`
	CreatedAt   time.Time `json:"created_at"`
	LastSeen    time.Time `json:"last_seen"`
}

// AlertConfig controls offline/recovery webhook notifications.
type AlertConfig struct {
	Enabled    bool   `json:"enabled"`
	WebhookURL string `json:"webhook_url"`
	DelaySec   int    `json:"delay_sec"`
}

// Token is a registration token used to enroll new nodes.
type Token struct {
	ID        string     `json:"id"`
	Token     string     `json:"token"`
	Type      string     `json:"type"` // once | shared
	Note      string     `json:"note"`
	MaxUses   int        `json:"max_uses"` // 0 = unlimited (shared only)
	Uses      int        `json:"uses"`
	Tags      []string   `json:"tags"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (t *Token) Valid(now time.Time) bool {
	if t.ExpiresAt != nil && now.After(*t.ExpiresAt) {
		return false
	}
	if t.Type == "once" && t.Uses >= 1 {
		return false
	}
	if t.MaxUses > 0 && t.Uses >= t.MaxUses {
		return false
	}
	return true
}

type state struct {
	AdminToken string            `json:"admin_token"`
	Alerts     AlertConfig       `json:"alerts"`
	Nodes      map[string]*Node  `json:"nodes"`
	Tokens     map[string]*Token `json:"tokens"`
}

// Store is a tiny JSON-file backed persistence layer.
type Store struct {
	mu   sync.RWMutex
	path string
	s    state
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &Store{path: filepath.Join(dir, "state.json")}
	st.s.Nodes = map[string]*Node{}
	st.s.Tokens = map[string]*Token{}
	b, err := os.ReadFile(st.path)
	if err == nil {
		if err := json.Unmarshal(b, &st.s); err != nil {
			return nil, err
		}
		if st.s.Nodes == nil {
			st.s.Nodes = map[string]*Node{}
		}
		if st.s.Tokens == nil {
			st.s.Tokens = map[string]*Token{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return st, nil
}

// saveLocked must be called with mu held.
func (st *Store) saveLocked() {
	b, _ := json.MarshalIndent(&st.s, "", "  ")
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, st.path)
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (st *Store) AdminToken(override string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if override != "" {
		return override
	}
	if st.s.AdminToken == "" {
		st.s.AdminToken = randHex(16)
		st.saveLocked()
	}
	return st.s.AdminToken
}

func (st *Store) GetAlertConfig() AlertConfig {
	st.mu.RLock()
	defer st.mu.RUnlock()
	c := st.s.Alerts
	if c.DelaySec <= 0 {
		c.DelaySec = 30
	}
	return c
}

func (st *Store) SetAlertConfig(c AlertConfig) AlertConfig {
	st.mu.Lock()
	defer st.mu.Unlock()
	if c.DelaySec < 5 {
		c.DelaySec = 5
	}
	if c.DelaySec > 600 {
		c.DelaySec = 600
	}
	st.s.Alerts = c
	st.saveLocked()
	return c
}

// EnsureLocalNode creates or refreshes the built-in local node ("local").
func (st *Store) EnsureLocalNode(hostname, osName, arch, ver string, ipv6 bool) *Node {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	n, ok := st.s.Nodes["local"]
	if !ok {
		n = &Node{
			ID:        "local",
			Name:      "本机节点",
			NameAuto:  true,
			Hostname:  hostname,
			OS:        osName,
			Arch:      arch,
			Version:   ver,
			IPv6:      ipv6,
			Enabled:   true,
			BuiltIn:   true,
			Tags:      []string{"local"},
			CreatedAt: now,
			LastSeen:  now,
		}
		st.s.Nodes["local"] = n
	} else {
		n.Hostname = hostname
		n.OS = osName
		n.Arch = arch
		n.Version = ver
		n.IPv6 = ipv6
		n.BuiltIn = true
		n.LastSeen = now
	}
	st.saveLocked()
	c := *n
	return &c
}

// ---- tokens ----

func (st *Store) CreateToken(typ, note string, maxUses int, expires time.Duration, tags []string) *Token {
	st.mu.Lock()
	defer st.mu.Unlock()
	if typ != "shared" {
		typ = "once"
		maxUses = 1
	}
	t := &Token{ID: randHex(4), Token: randHex(16), Type: typ, Note: note, MaxUses: maxUses, Tags: cleanTags(tags), CreatedAt: time.Now()}
	if expires > 0 {
		e := time.Now().Add(expires)
		t.ExpiresAt = &e
	}
	st.s.Tokens[t.ID] = t
	st.saveLocked()
	c := *t
	return &c
}

func (st *Store) ListTokens() []Token {
	st.mu.RLock()
	defer st.mu.RUnlock()
	out := make([]Token, 0, len(st.s.Tokens))
	for _, t := range st.s.Tokens {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (st *Store) DeleteToken(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.s.Tokens[id]; !ok {
		return false
	}
	delete(st.s.Tokens, id)
	st.saveLocked()
	return true
}

// RegisterNode consumes a token and creates a node. Returns node and plaintext secret.
func (st *Store) RegisterNode(token, hostname, osName, arch, ver string) (*Node, string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var tk *Token
	for _, t := range st.s.Tokens {
		if subtle.ConstantTimeCompare([]byte(t.Token), []byte(token)) == 1 {
			tk = t
			break
		}
	}
	now := time.Now()
	if tk == nil || !tk.Valid(now) {
		return nil, "", errors.New("注册令牌无效或已过期")
	}
	tk.Uses++
	secret := randHex(24)
	if len(hostname) > 64 {
		hostname = hostname[:64]
	}
	n := &Node{
		ID: randHex(6), Name: hostname, NameAuto: true, SecretHash: hashSecret(secret),
		Hostname: hostname, OS: osName, Arch: arch, Version: ver, Enabled: true,
		Tags: append([]string(nil), tk.Tags...), TokenID: tk.ID, CreatedAt: now,
	}
	if n.Name == "" {
		n.Name = "node-" + n.ID
	}
	st.s.Nodes[n.ID] = n
	st.saveLocked()
	c := *n
	return &c, secret, nil
}

// ---- nodes ----

func (st *Store) AuthNode(id, secret string) (*Node, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	n, ok := st.s.Nodes[id]
	if !ok {
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(n.SecretHash), []byte(hashSecret(secret))) != 1 {
		return nil, false
	}
	c := *n
	return &c, true
}

func (st *Store) GetNode(id string) (*Node, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	n, ok := st.s.Nodes[id]
	if !ok {
		return nil, false
	}
	c := *n
	return &c, true
}

// UpdateNode applies fn to the node under lock and persists.
func (st *Store) UpdateNode(id string, fn func(n *Node)) (*Node, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	n, ok := st.s.Nodes[id]
	if !ok {
		return nil, false
	}
	fn(n)
	st.saveLocked()
	c := *n
	return &c, true
}

func (st *Store) DeleteNode(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.s.Nodes[id]; !ok {
		return false
	}
	delete(st.s.Nodes, id)
	st.saveLocked()
	return true
}

func (st *Store) ListNodes() []Node {
	st.mu.RLock()
	defer st.mu.RUnlock()
	out := make([]Node, 0, len(st.s.Nodes))
	for _, n := range st.s.Nodes {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CountryCode != out[j].CountryCode {
			return out[i].CountryCode < out[j].CountryCode
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// CountNamePrefix counts nodes (other than exclude) whose name starts with prefix.
func (st *Store) CountNamePrefix(prefix, exclude string) int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	c := 0
	for _, n := range st.s.Nodes {
		if n.ID != exclude && len(n.Name) >= len(prefix) && n.Name[:len(prefix)] == prefix {
			c++
		}
	}
	return c
}

func cleanTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		if len(t) > 32 {
			t = t[:32]
		}
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}
