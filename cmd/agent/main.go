// Command group-ping-agent runs a probe node that connects to a group-ping server.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/hanhan258/group-ping/internal/agent"
	"github.com/hanhan258/group-ping/internal/version"
)

func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		return "agent.json"
	}
	return "/etc/group-ping/agent.json"
}

func usage() {
	fmt.Fprintf(os.Stderr, `group-ping-agent %s

用法:
  group-ping-agent register -server URL -token TOKEN [-config PATH]   注册节点
  group-ping-agent run [-config PATH]                                运行节点
  group-ping-agent -server URL -token TOKEN                          未注册则注册，然后运行
  group-ping-agent version
`, version.Version)
}

func main() {
	log.SetFlags(log.LstdFlags)
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	fs.Usage = usage
	server := fs.String("server", os.Getenv("GP_SERVER"), "服务器地址，如 https://ping.example.com")
	token := fs.String("token", os.Getenv("GP_TOKEN"), "注册令牌")
	cfgPath := fs.String("config", envOr("GP_CONFIG", defaultConfigPath()), "配置文件路径")
	_ = fs.Parse(args)

	switch cmd {
	case "version":
		fmt.Println(version.Version)
	case "register":
		cfg, err := agent.Register(*server, *token, *cfgPath)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("注册成功，节点 ID: %s，配置已保存到 %s\n", cfg.NodeID, *cfgPath)
	case "run", "":
		cfg, err := agent.LoadConfig(*cfgPath)
		if err != nil {
			if cmd == "" && *token != "" {
				cfg, err = agent.Register(*server, *token, *cfgPath)
			}
			if err != nil {
				log.Fatalf("加载配置失败: %v", err)
			}
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		log.Printf("group-ping-agent %s 启动，服务器 %s", version.Version, cfg.Server)
		_ = agent.Run(ctx, cfg)
	default:
		usage()
		os.Exit(2)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
