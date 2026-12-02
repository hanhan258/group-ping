package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/hanhan258/group-ping/internal/agent"
	"github.com/hanhan258/group-ping/internal/protocol"
)

// Event is delivered to a measurement subscriber.
type Event struct {
	NodeID string
	Type   string // result | done
	Result *protocol.Result
	Done   *protocol.Done
}

type agentConn struct {
	nodeID string
	conn   *websocket.Conn
	cancel context.CancelFunc
}

type pendingTask struct {
	nodeID string
	ch     chan<- Event
	cancel context.CancelFunc
}

// Hub tracks connected agents (plus an optional built-in local node)
// and routes task results back to subscribers.
type Hub struct {
	mu          sync.RWMutex
	agents      map[string]*agentConn
	pending     map[string]pendingTask // task id -> subscriber
	localID     string
	localOnline bool
}

func NewHub() *Hub {
	return &Hub{agents: map[string]*agentConn{}, pending: map[string]pendingTask{}}
}

func (h *Hub) SetLocal(id string, online bool) {
	h.mu.Lock()
	h.localID = id
	h.localOnline = online
	h.mu.Unlock()
}

func (h *Hub) IsOnline(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.localOnline && id == h.localID {
		return true
	}
	_, ok := h.agents[id]
	return ok
}

func (h *Hub) OnlineCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := len(h.agents)
	if h.localOnline {
		n++
	}
	return n
}

// attach registers a connection, kicking any previous connection of the same node.
func (h *Hub) attach(ac *agentConn) {
	h.mu.Lock()
	old := h.agents[ac.nodeID]
	h.agents[ac.nodeID] = ac
	h.mu.Unlock()
	if old != nil {
		old.conn.Close(websocket.StatusPolicyViolation, "replaced by new connection")
		old.cancel()
	}
}

// detach removes the connection and fails its pending tasks.
func (h *Hub) detach(ac *agentConn) {
	h.mu.Lock()
	if h.agents[ac.nodeID] == ac {
		delete(h.agents, ac.nodeID)
	}
	var failed []string
	for id, p := range h.pending {
		if p.nodeID == ac.nodeID {
			failed = append(failed, id)
		}
	}
	h.mu.Unlock()
	for _, id := range failed {
		h.deliverDone(id, &protocol.Done{Type: protocol.TypeDone, ID: id, Error: "节点连接断开"})
	}
}

// Kick disconnects a node (e.g. when deleted or disabled).
func (h *Hub) Kick(id string) {
	h.mu.Lock()
	if id == h.localID {
		h.localOnline = false
	}
	ac := h.agents[id]
	h.mu.Unlock()
	if ac != nil {
		ac.conn.Close(websocket.StatusPolicyViolation, "kicked")
		ac.cancel()
	}
}

// SendUpgrade pushes an upgrade command to a connected remote agent.
func (h *Hub) SendUpgrade(ctx context.Context, nodeID string, u protocol.Upgrade) error {
	h.mu.RLock()
	ac := h.agents[nodeID]
	h.mu.RUnlock()
	if ac == nil {
		return errOffline
	}
	u.Type = protocol.TypeUpgrade
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return ac.conn.Write(wctx, websocket.MessageText, protocol.Marshal(u))
}

var errOffline = errors.New("节点不在线")

// Dispatch sends a task to a node and routes its events to ch.
func (h *Hub) Dispatch(ctx context.Context, nodeID string, t protocol.Task, ch chan<- Event) error {
	h.mu.Lock()
	isLocal := h.localOnline && nodeID == h.localID
	ac := h.agents[nodeID]
	if !isLocal && ac == nil {
		h.mu.Unlock()
		return errOffline
	}
	h.pending[t.ID] = pendingTask{nodeID: nodeID, ch: ch}
	h.mu.Unlock()

	if isLocal {
		dur := 2 * time.Minute
		if t.Continuous {
			dur = 30 * time.Minute
		}
		tctx, cancel := context.WithTimeout(ctx, dur)
		h.mu.Lock()
		if p, ok := h.pending[t.ID]; ok {
			p.cancel = cancel
			h.pending[t.ID] = p
		}
		h.mu.Unlock()
		go func() {
			defer cancel()
			agent.RunTask(tctx, t, func(v any) {
				switch m := v.(type) {
				case protocol.Result:
					cp := m
					h.deliver(t.ID, Event{NodeID: nodeID, Type: protocol.TypeResult, Result: &cp}, false)
				case protocol.Done:
					cp := m
					h.deliver(t.ID, Event{NodeID: nodeID, Type: protocol.TypeDone, Done: &cp}, true)
				}
			})
		}()
		return nil
	}

	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	t.Type = protocol.TypeTask
	if err := ac.conn.Write(wctx, websocket.MessageText, protocol.Marshal(t)); err != nil {
		h.Cancel(t.ID)
		return err
	}
	return nil
}

// Cancel stops routing events for a task and tells the node to stop probing.
func (h *Hub) Cancel(taskID string) {
	h.mu.Lock()
	p, ok := h.pending[taskID]
	delete(h.pending, taskID)
	var ac *agentConn
	if ok {
		ac = h.agents[p.nodeID]
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	if p.cancel != nil {
		p.cancel()
	}
	if ac != nil {
		go func() {
			wctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = ac.conn.Write(wctx, websocket.MessageText, protocol.Marshal(protocol.Cancel{
				Type: protocol.TypeCancel, ID: taskID,
			}))
		}()
	}
}

func (h *Hub) deliver(taskID string, ev Event, final bool) {
	h.mu.Lock()
	p, ok := h.pending[taskID]
	if ok && final {
		delete(h.pending, taskID)
	}
	h.mu.Unlock()
	if !ok || p.nodeID != ev.NodeID {
		return
	}
	select {
	case p.ch <- ev:
	default: // subscriber too slow / gone; drop
	}
}

func (h *Hub) deliverDone(taskID string, d *protocol.Done) {
	h.mu.RLock()
	p, ok := h.pending[taskID]
	h.mu.RUnlock()
	if !ok {
		return
	}
	h.deliver(taskID, Event{NodeID: p.nodeID, Type: protocol.TypeDone, Done: d}, true)
}

// serve runs the read loop for one agent connection.
func (h *Hub) serve(ctx context.Context, ac *agentConn, onHello func(protocol.Hello)) {
	h.attach(ac)
	defer h.detach(ac)

	// server-side keepalive
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, c := context.WithTimeout(ctx, 10*time.Second)
				err := ac.conn.Ping(pctx)
				c()
				if err != nil {
					ac.cancel()
					return
				}
			}
		}
	}()

	for {
		_, data, err := ac.conn.Read(ctx)
		if err != nil {
			return
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.Type {
		case protocol.TypeHello:
			var m protocol.Hello
			if json.Unmarshal(data, &m) == nil && onHello != nil {
				onHello(m)
			}
		case protocol.TypeResult:
			var m protocol.Result
			if json.Unmarshal(data, &m) == nil {
				h.deliver(m.ID, Event{NodeID: ac.nodeID, Type: env.Type, Result: &m}, false)
			}
		case protocol.TypeDone:
			var m protocol.Done
			if json.Unmarshal(data, &m) == nil {
				h.deliver(m.ID, Event{NodeID: ac.nodeID, Type: env.Type, Done: &m}, true)
			}
		default:
			log.Printf("node %s: unknown message type %q", ac.nodeID, env.Type)
		}
	}
}
