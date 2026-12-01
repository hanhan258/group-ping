package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Config is persisted on disk after registration.
type Config struct {
	Server string `json:"server"`
	NodeID string `json:"node_id"`
	Secret string `json:"secret"`
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Server == "" || c.NodeID == "" || c.Secret == "" {
		return nil, errors.New("配置文件不完整，请先执行 register")
	}
	return &c, nil
}

func SaveConfig(path string, c *Config) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(path, b, 0o600)
}
