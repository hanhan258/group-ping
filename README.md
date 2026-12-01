# group-ping

分布式聚合 Ping 服务 —— 把你的多台服务器聚合起来，在 Web 端输入一个 IP / 域名，由所有节点同时发起延迟测试，结果实时展示。

- 🌏 **多节点并发**：支持 ICMP Ping / TCP Ping / HTTP 测速 / DNS 解析对比，SSE 实时推送 + 内置世界延迟分布地图
- 🖥️ **开箱即用**：服务端启动后**默认自带本机测速节点**（`-local-node=false` 可关闭），无需额外配置即可立即测试
- ⚡ **一条命令加节点**：后台生成安装命令，粘贴到服务器即上线（systemd / OpenRC / Docker），支持后台一键在线升级
- 🏷️ **自动识别 & 告警**：根据出口 IP 自动识别国家、城市、运营商、ASN 并命名；支持节点掉线/恢复 Webhook 告警（飞书/钉钉/企微/Discord/通用）
- 🔐 **安全**：禁止探测内网/保留地址、按 IP 限频、Agent 只执行固定类型任务
- 📦 **单文件部署**：Server 与 Agent 都是单个 Go 二进制，前端与地图均内嵌，零外部 CDN 依赖

## 快速开始

### 1. 部署服务端

```bash
git clone https://github.com/hanhan258/group-ping.git && cd group-ping
make                     # 编译 server 和全部平台的 agent 到 dist/
./dist/group-ping-server -listen :8080 -public-url http://你的域名或IP:8080
```

或使用 Docker：

```bash
docker build -t group-ping .
docker run -d --name group-ping -p 8080:8080 -v gp-data:/app/data \
  -e GP_PUBLIC_URL=http://你的域名或IP:8080 group-ping
```

启动日志中会打印**管理令牌**。生产环境建议在前面加 Caddy / Nginx 提供 HTTPS，并开启 `-trust-proxy`。

> Nginx 反代时需关闭缓冲以支持 SSE 与 WebSocket：`proxy_buffering off; proxy_http_version 1.1; proxy_set_header Upgrade $http_upgrade; proxy_set_header Connection "upgrade";`

### 2. 添加节点

打开 `http://服务器:8080/admin.html`，输入管理令牌 → 「生成安装命令」，在节点服务器上执行：

```bash
curl -fsSL http://服务器:8080/install.sh | sudo sh -s -- --token <TOKEN>
```

卸载：`curl -fsSL http://服务器:8080/install.sh | sudo sh -s -- uninstall`

### 3. 开始测试

打开 `http://服务器:8080/`，输入目标即可。

## 文档

- [开发文档](docs/DEVELOPMENT.md)：架构、协议、API、安全设计、路线图
