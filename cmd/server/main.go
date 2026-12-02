// Command group-ping-server runs the central controller and web UI.
package main

import (
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/hanhan258/group-ping/internal/server"
	"github.com/hanhan258/group-ping/internal/version"
	"github.com/hanhan258/group-ping/web"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func envBool(k string, d bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func envInt(k string, d int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

func main() {
	var cfg server.Config
	flag.StringVar(&cfg.Listen, "listen", env("GP_LISTEN", ":28473"), "监听地址")
	flag.StringVar(&cfg.PublicURL, "public-url", env("GP_PUBLIC_URL", ""), "对外访问地址，用于生成安装命令")
	flag.StringVar(&cfg.AdminToken, "admin-token", env("GP_ADMIN_TOKEN", ""), "管理令牌（为空则自动生成并保存）")
	flag.StringVar(&cfg.DataDir, "data", env("GP_DATA", "data"), "数据目录")
	flag.StringVar(&cfg.DistDir, "dist", env("GP_DIST", "dist"), "Agent 二进制目录")
	flag.BoolVar(&cfg.TrustProxy, "trust-proxy", envBool("GP_TRUST_PROXY", false), "信任 X-Forwarded-* 头")
	flag.BoolVar(&cfg.Geo, "geo", envBool("GP_GEO", true), "自动查询节点 IP 归属")
	flag.BoolVar(&cfg.LocalNode, "local-node", envBool("GP_LOCAL_NODE", true), "默认启用内置本机测速节点")
	flag.IntVar(&cfg.RatePerMin, "rate", envInt("GP_RATE", 10), "每个 IP 每分钟可发起的测试次数")
	showVer := flag.Bool("version", false, "显示版本")
	flag.Parse()
	if *showVer {
		println(version.Version)
		return
	}

	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		log.Fatal(err)
	}
	s, err := server.New(cfg, static, web.InstallScript)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("group-ping-server %s listening on %s", version.Version, cfg.Listen)
	log.Printf("管理令牌: %s  (后台地址 /admin.html)", s.AdminToken())

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
