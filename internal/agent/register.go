package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/hanhan258/group-ping/internal/version"
)

type registerRequest struct {
	Token    string `json:"token"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Version  string `json:"version"`
}

type registerResponse struct {
	NodeID string `json:"node_id"`
	Secret string `json:"secret"`
	Error  string `json:"error"`
}

// Register exchanges a registration token for node credentials and saves them.
func Register(server, token, configPath string) (*Config, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" || token == "" {
		return nil, fmt.Errorf("server 和 token 不能为空")
	}
	host, _ := os.Hostname()
	body, _ := json.Marshal(registerRequest{
		Token: token, Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version.Version,
	})
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Post(server+"/api/agent/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("连接服务器失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var r registerResponse
	_ = json.Unmarshal(raw, &r)
	if resp.StatusCode != http.StatusOK {
		if r.Error == "" {
			r.Error = strings.TrimSpace(string(raw))
		}
		return nil, fmt.Errorf("注册失败 (%d): %s", resp.StatusCode, r.Error)
	}
	cfg := &Config{Server: server, NodeID: r.NodeID, Secret: r.Secret}
	if err := SaveConfig(configPath, cfg); err != nil {
		return nil, fmt.Errorf("保存配置失败: %w", err)
	}
	return cfg, nil
}
