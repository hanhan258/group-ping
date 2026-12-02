package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
)

const maxShareBytes = 256 << 10
const maxShareFiles = 500

func (s *Server) shareDir() string {
	return filepath.Join(s.cfg.DataDir, "shares")
}

func validShareID(id string) bool {
	if len(id) < 6 || len(id) > 16 {
		return false
	}
	for _, r := range id {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func (s *Server) saveShare(raw []byte) (string, error) {
	if len(raw) == 0 || len(raw) > maxShareBytes || !json.Valid(raw) {
		return "", errors.New("分享数据无效或过大")
	}
	dir := s.shareDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	id := randHex(4)
	if err := os.WriteFile(filepath.Join(dir, id+".json"), raw, 0o600); err != nil {
		return "", err
	}
	go pruneShares(dir)
	return id, nil
}

func (s *Server) loadShare(id string) ([]byte, error) {
	if !validShareID(id) {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(filepath.Join(s.shareDir(), id+".json"))
}

func pruneShares(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxShareFiles {
		return
	}
	type item struct {
		name string
		mod  int64
	}
	list := make([]item, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			list = append(list, item{name: e.Name(), mod: info.ModTime().UnixNano()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod < list[j].mod })
	for i := 0; i < len(list)-maxShareFiles; i++ {
		_ = os.Remove(filepath.Join(dir, list[i].name))
	}
}
