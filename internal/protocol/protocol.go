// Package protocol defines the messages exchanged between server and agent.
package protocol

import "encoding/json"

// Message types.
const (
	TypeHello   = "hello"
	TypeWelcome = "welcome"
	TypeTask    = "task"
	TypeCancel  = "cancel"
	TypeResult  = "result"
	TypeDone    = "done"
	TypeUpgrade = "upgrade"
)

// Task kinds.
const (
	KindPing   = "ping"
	KindTCPing = "tcping"
	KindHTTP   = "http"
	KindDNS    = "dns"
	KindTrace  = "trace"
)

// Limits enforced on both server and agent side.
const (
	MaxCount     = 10
	MaxTimeoutMs = 10000
	MinInterval  = 200
)

// Envelope is used to peek the type of an incoming message.
type Envelope struct {
	Type string `json:"type"`
}

type Hello struct {
	Type     string `json:"type"`
	Version  string `json:"version"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Hostname string `json:"hostname"`
	IPv6     bool   `json:"ipv6"`
}

type Welcome struct {
	Type   string `json:"type"`
	NodeID string `json:"node_id"`
	Name   string `json:"name"`
}

type Upgrade struct {
	Type    string `json:"type"`
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

type Cancel struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type Hop struct {
	TTL  int     `json:"ttl"`
	IP   string  `json:"ip,omitempty"`
	RTT  float64 `json:"rtt_ms,omitempty"`
	Loss bool    `json:"loss,omitempty"`
	Geo  string  `json:"geo,omitempty"`
	ASN  string  `json:"asn,omitempty"`
}

type Task struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Target     string `json:"target"`
	Count      int    `json:"count"`
	Continuous bool   `json:"continuous,omitempty"`
	IntervalMs int    `json:"interval_ms"`
	TimeoutMs  int    `json:"timeout_ms"`
	Port       int    `json:"port,omitempty"`
	IPVersion  int    `json:"ip_version,omitempty"` // 0 = auto, 4, 6
}

// Sanitize clamps task parameters into safe bounds.
func (t *Task) Sanitize() {
	if t.Kind == KindDNS || t.Kind == KindTrace {
		t.Continuous = false
		t.Count = 1
	} else if t.Continuous {
		t.Count = 0
	} else if t.Kind == KindHTTP {
		if t.Count <= 0 {
			t.Count = 1
		}
		if t.Count > 4 {
			t.Count = 4
		}
	} else {
		if t.Count <= 0 {
			t.Count = 4
		}
		if t.Count > MaxCount {
			t.Count = MaxCount
		}
	}
	maxT := 5000
	defT := 2000
	if t.Kind == KindHTTP {
		maxT = MaxTimeoutMs
		defT = 8000
	}
	if t.TimeoutMs <= 0 || t.TimeoutMs > maxT {
		t.TimeoutMs = defT
	}
	if t.IntervalMs < MinInterval {
		t.IntervalMs = 1000
	}
	if t.IntervalMs > 5000 {
		t.IntervalMs = 5000
	}
	if t.Kind == KindTCPing && (t.Port <= 0 || t.Port > 65535) {
		t.Port = 80
	}
	if t.IPVersion != 4 && t.IPVersion != 6 {
		t.IPVersion = 0
	}
}

type Result struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Seq        int      `json:"seq"`
	IP         string   `json:"ip,omitempty"`
	RTT        float64  `json:"rtt_ms"`
	TTL        int      `json:"ttl,omitempty"`
	HTTPStatus int      `json:"http_status,omitempty"`
	DNSRecords []string `json:"dns_records,omitempty"`
	Hop        *Hop     `json:"hop,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Timeout    bool     `json:"timeout,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type Done struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	IP         string   `json:"ip,omitempty"`
	Sent       int      `json:"sent"`
	Recv       int      `json:"recv"`
	Loss       float64  `json:"loss"`
	Min        float64  `json:"min"`
	Avg        float64  `json:"avg"`
	Max        float64  `json:"max"`
	StdDev     float64  `json:"stddev"`
	HTTPStatus int      `json:"http_status,omitempty"`
	DNSRecords []string `json:"dns_records,omitempty"`
	Hops       []Hop    `json:"hops,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// Marshal is a helper that ignores errors for well-formed structs.
func Marshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
