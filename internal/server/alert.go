package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

type alerter struct {
	store   *Store
	hub     *Hub
	mu      sync.Mutex
	timers  map[string]*time.Timer
	alerted map[string]bool
}

func newAlerter(st *Store, h *Hub) *alerter {
	return &alerter{
		store:   st,
		hub:     h,
		timers:  map[string]*time.Timer{},
		alerted: map[string]bool{},
	}
}

func (a *alerter) OnOnline(n Node) {
	a.mu.Lock()
	if t, ok := a.timers[n.ID]; ok {
		t.Stop()
		delete(a.timers, n.ID)
	}
	wasAlerted := a.alerted[n.ID]
	delete(a.alerted, n.ID)
	a.mu.Unlock()

	if !wasAlerted {
		return
	}
	cfg := a.store.GetAlertConfig()
	if !cfg.Enabled || cfg.WebhookURL == "" {
		return
	}
	title := fmt.Sprintf("[Group Ping] 节点恢复上线: %s", n.Name)
	text := fmt.Sprintf("节点 %s (%s) 已恢复在线。", n.Name, n.IP)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := sendWebhook(ctx, cfg.WebhookURL, "node_online", title, text); err != nil {
			log.Printf("发送恢复告警失败: %v", err)
		}
	}()
}

func (a *alerter) OnOffline(n Node) {
	cfg := a.store.GetAlertConfig()
	if !cfg.Enabled || cfg.WebhookURL == "" {
		return
	}
	a.mu.Lock()
	if t, ok := a.timers[n.ID]; ok {
		t.Stop()
	}
	delay := time.Duration(cfg.DelaySec) * time.Second
	a.timers[n.ID] = time.AfterFunc(delay, func() {
		a.mu.Lock()
		delete(a.timers, n.ID)
		if a.hub.IsOnline(n.ID) {
			a.mu.Unlock()
			return
		}
		cur, ok := a.store.GetNode(n.ID)
		if !ok || !cur.Enabled {
			a.mu.Unlock()
			return
		}
		a.alerted[n.ID] = true
		a.mu.Unlock()

		c := a.store.GetAlertConfig()
		if !c.Enabled || c.WebhookURL == "" {
			return
		}
		title := fmt.Sprintf("[Group Ping] 节点离线告警: %s", cur.Name)
		text := fmt.Sprintf("节点 %s (%s) 已离线超过 %d 秒。", cur.Name, cur.IP, c.DelaySec)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := sendWebhook(ctx, c.WebhookURL, "node_offline", title, text); err != nil {
			log.Printf("发送离线告警失败: %v", err)
		}
	})
	a.mu.Unlock()
}

var alertClient = &http.Client{Timeout: 10 * time.Second}

func sendWebhook(ctx context.Context, rawURL, event, title, text string) error {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return fmt.Errorf("Webhook URL 必须以 http:// 或 https:// 开头")
	}
	low := strings.ToLower(rawURL)
	var payload any
	switch {
	case strings.Contains(low, "oapi.dingtalk.com"):
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": title + "\n" + text}}
	case strings.Contains(low, "open.feishu.cn") || strings.Contains(low, "open.larksuite.com"):
		payload = map[string]any{"msg_type": "text", "content": map[string]string{"text": title + "\n" + text}}
	case strings.Contains(low, "discord.com/api/webhooks"):
		payload = map[string]any{"content": "**" + title + "**\n" + text}
	case strings.Contains(low, "qyapi.weixin.qq.com"):
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": title + "\n" + text}}
	default:
		payload = map[string]any{
			"event":     event,
			"title":     title,
			"text":      text,
			"timestamp": time.Now().Format(time.RFC3339),
		}
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := alertClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
