package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type geoInfo struct {
	Status      string  `json:"status"`
	Message     string  `json:"message"`
	Query       string  `json:"query"`
	Country     string  `json:"country"`
	CountryCode string  `json:"countryCode"`
	RegionName  string  `json:"regionName"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	ISP         string  `json:"isp"`
	Org         string  `json:"org"`
	AS          string  `json:"as"`
}

var (
	geoClient = &http.Client{Timeout: 8 * time.Second}
	geoMu     sync.RWMutex
	geoCache  = map[string]geoCacheEntry{}
)

type geoCacheEntry struct {
	info *geoInfo
	at   time.Time
}

func lookupGeo(ctx context.Context, ip string) (*geoInfo, error) {
	if ip != "" {
		geoMu.RLock()
		if e, ok := geoCache[ip]; ok && time.Since(e.at) < 30*time.Minute {
			geoMu.RUnlock()
			return e.info, nil
		}
		geoMu.RUnlock()
	}
	u := "http://ip-api.com/json/" + url.PathEscape(ip) +
		"?fields=status,message,query,country,countryCode,regionName,city,lat,lon,isp,org,as&lang=zh-CN"
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := geoClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var g geoInfo
	if err := json.NewDecoder(resp.Body).Decode(&g); err != nil {
		return nil, err
	}
	if g.Status != "success" {
		return nil, fmt.Errorf("geo lookup failed: %s", g.Message)
	}
	if key := ip; key != "" {
		geoMu.Lock()
		if len(geoCache) > 2000 {
			geoCache = map[string]geoCacheEntry{}
		}
		geoCache[key] = geoCacheEntry{info: &g, at: time.Now()}
		geoMu.Unlock()
	}
	return &g, nil
}

func shortISP(isp, org string) string {
	s := isp
	if s == "" {
		s = org
	}
	low := strings.ToLower(s)
	known := []struct{ k, v string }{
		{"china telecom", "电信"}, {"chinanet", "电信"}, {"china unicom", "联通"}, {"china169", "联通"},
		{"china mobile", "移动"}, {"cmnet", "移动"}, {"alibaba", "阿里云"}, {"aliyun", "阿里云"},
		{"tencent", "腾讯云"}, {"huawei", "华为云"}, {"amazon", "AWS"}, {"google", "Google"},
		{"microsoft", "Azure"}, {"digitalocean", "DO"}, {"constant company", "Vultr"}, {"vultr", "Vultr"},
		{"linode", "Linode"}, {"akamai", "Akamai"}, {"oracle", "Oracle"}, {"hetzner", "Hetzner"},
		{"ovh", "OVH"}, {"cloudflare", "Cloudflare"},
	}
	for _, k := range known {
		if strings.Contains(low, k.k) {
			return k.v
		}
	}
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '.' || r == '-' })
	if len(f) == 0 {
		return "ISP"
	}
	w := f[0]
	if len(w) > 12 {
		w = w[:12]
	}
	return w
}
