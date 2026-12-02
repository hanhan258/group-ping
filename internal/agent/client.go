package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/hanhan258/group-ping/internal/protocol"
	"github.com/hanhan258/group-ping/internal/version"
)

const maxConcurrentTasks = 16

// Run connects to the server and processes tasks forever, reconnecting on failure.
func Run(ctx context.Context, cfg *Config) error {
	backoff := time.Second
	for {
		start := time.Now()
		err := session(ctx, cfg)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		log.Printf("连接断开: %v，%s 后重连", err, backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

func wsURL(server string) string {
	u := strings.TrimRight(server, "/")
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + "/api/agent/ws"
}

func session(ctx context.Context, cfg *Config) error {
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Authorization", "Bearer "+cfg.NodeID+":"+cfg.Secret)
	conn, resp, err := websocket.Dial(dialCtx, wsURL(cfg.Server), &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("鉴权失败，节点可能已被删除，请重新注册")
		}
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	ctx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()

	send := func(v any) {
		wctx, c := context.WithTimeout(ctx, 10*time.Second)
		defer c()
		if err := conn.Write(wctx, websocket.MessageText, protocol.Marshal(v)); err != nil {
			cancelSession()
		}
	}

	host, _ := os.Hostname()
	send(protocol.Hello{
		Type: protocol.TypeHello, Version: version.Version, OS: runtime.GOOS,
		Arch: runtime.GOARCH, Hostname: host, IPv6: HasIPv6(),
	})

	// keepalive
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, c := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				c()
				if err != nil {
					cancelSession()
					return
				}
			}
		}
	}()

	sem := make(chan struct{}, maxConcurrentTasks)
	var taskMu sync.Mutex
	running := map[string]context.CancelFunc{}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.Type {
		case protocol.TypeWelcome:
			var w protocol.Welcome
			_ = json.Unmarshal(data, &w)
			log.Printf("已连接服务器，节点 %s (%s)", w.Name, w.NodeID)
		case protocol.TypeTask:
			var t protocol.Task
			if json.Unmarshal(data, &t) != nil || t.ID == "" {
				continue
			}
			select {
			case sem <- struct{}{}:
				dur := 2 * time.Minute
				if t.Continuous {
					dur = 30 * time.Minute
				}
				tctx, c := context.WithTimeout(ctx, dur)
				taskMu.Lock()
				running[t.ID] = c
				taskMu.Unlock()
				go func() {
					defer func() {
						c()
						taskMu.Lock()
						delete(running, t.ID)
						taskMu.Unlock()
						<-sem
					}()
					RunTask(tctx, t, send)
				}()
			default:
				send(protocol.Done{Type: protocol.TypeDone, ID: t.ID, Error: "节点繁忙"})
			}
		case protocol.TypeCancel:
			var m protocol.Cancel
			if json.Unmarshal(data, &m) == nil && m.ID != "" {
				taskMu.Lock()
				if c, ok := running[m.ID]; ok {
					c()
				}
				taskMu.Unlock()
			}
		case protocol.TypeUpgrade:
			var u protocol.Upgrade
			if json.Unmarshal(data, &u) == nil && u.URL != "" {
				go selfUpgrade(cfg, u)
			}
		}
	}
}
