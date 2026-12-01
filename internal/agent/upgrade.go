package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hanhan258/group-ping/internal/protocol"
)

// selfUpgrade downloads a new binary from the server, verifies its SHA-256,
// replaces the current executable, and exits so the service manager restarts it.
func selfUpgrade(cfg *Config, u protocol.Upgrade) {
	if !strings.HasPrefix(u.URL, "/download/group-ping-agent-") || strings.Contains(u.URL, "..") {
		log.Printf("忽略非法升级地址: %s", u.URL)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		log.Printf("升级失败(获取路径): %v", err)
		return
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}

	dlURL := strings.TrimRight(cfg.Server, "/") + u.URL
	log.Printf("开始升级到 %s: %s", u.Version, dlURL)

	cli := &http.Client{Timeout: 2 * time.Minute}
	resp, err := cli.Get(dlURL)
	if err != nil {
		log.Printf("升级下载失败: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("升级下载返回 %d", resp.StatusCode)
		return
	}

	tmp, err := os.CreateTemp(filepath.Dir(exe), ".group-ping-upgrade-*")
	if err != nil {
		log.Printf("创建临时文件失败: %v", err)
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 64<<20)); err != nil {
		log.Printf("写入升级文件失败: %v", err)
		return
	}
	_ = tmp.Close()

	gotHash := hex.EncodeToString(h.Sum(nil))
	if u.SHA256 != "" && !strings.EqualFold(gotHash, u.SHA256) {
		log.Printf("升级校验失败: 期望 %s 实际 %s", u.SHA256, gotHash)
		return
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmpPath, 0o755)
	}

	if runtime.GOOS == "windows" {
		oldPath := exe + ".old"
		_ = os.Remove(oldPath)
		if err := os.Rename(exe, oldPath); err != nil {
			log.Printf("重命名旧程序失败: %v", err)
			return
		}
	}
	if err := os.Rename(tmpPath, exe); err != nil {
		log.Printf("替换二进制失败: %v", err)
		return
	}
	cleanup = false
	log.Printf("升级完成 (%s)，退出以重启服务", u.Version)
	os.Exit(0)
}
