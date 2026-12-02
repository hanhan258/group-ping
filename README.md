# group-ping

分布式聚合 Ping 服务 —— 把你的多台服务器聚合起来，在 Web 端输入一个 IP / 域名，由所有节点同时发起延迟测试，结果实时展示。

- 🌏 **多节点并发**：支持 ICMP Ping / TCP Ping / HTTP 测速 / DNS 解析 / 路由追踪（CN2/9929/CMIN2 线路识别）
- 📈 **持续监测 & 分享**：支持单次测试与持续测试（实时延迟折线图），支持一键生成结果分享短链（`/r/{id}`）与导出 CSV
- 🎨 **ITDog 布局 + macOS 毛玻璃 UI**：中国省级地图 / 世界飞线 / 延迟对比 / 实时曲线一键切换，支持深浅毛玻璃主题
- 🖥️ **开箱即用**：服务端启动后**默认自带本机测速节点**（`-local-node=false` 可关闭），无需额外配置即可立即测试
- ⚡ **一条命令加节点**：后台生成安装命令，粘贴到服务器即上线（systemd / OpenRC / Docker），支持后台一键在线升级
- 🏷️ **自动识别 & 告警**：根据出口 IP 自动识别国家、城市、运营商、ASN 并命名；支持节点掉线/恢复 Webhook 告警（飞书/钉钉/企微/Discord/通用）
- 🔐 **安全**：禁止探测内网/保留地址、按 IP 限频、Agent 只执行固定类型任务
- 📦 **单文件部署**：Server 与 Agent 都是单个 Go 二进制，支持 Docker Compose + Caddy 自动 HTTPS / Cloudflare Tunnel 穿透

## 快速开始

### 方式一：生产一键部署（推荐）

#### A. 公网 VPS + Caddy 自动 HTTPS
```bash
git clone https://github.com/hanhan258/group-ping.git && cd group-ping/deploy
cp .env.example .env      # 修改 DOMAIN、PUBLIC_URL、GP_ADMIN_TOKEN
docker compose --profile caddy up -d
```

#### B. 任意机器 / 无公网 IP + Cloudflare Tunnel
在 Cloudflare Zero Trust → Networks → Tunnels 创建隧道，Public Hostname 指向 `http://group-ping:28473`，把 Tunnel Token 填入 `.env` 的 `CF_TUNNEL_TOKEN`：
```bash
cd group-ping/deploy
cp .env.example .env
docker compose --profile cloudflare up -d
```

### 方式二：源码编译运行

```bash
git clone https://github.com/hanhan258/group-ping.git && cd group-ping
make                     # 编译 server 和全部平台的 agent 到 dist/
./dist/group-ping-server -listen :28473 -public-url http://你的域名或IP:28473
```

启动日志中会打印**管理令牌**。生产环境建议在前面加 Caddy / Nginx 提供 HTTPS，并开启 `-trust-proxy`。

> Nginx 反代时需关闭缓冲以支持 SSE 与 WebSocket：`proxy_buffering off; proxy_http_version 1.1; proxy_set_header Upgrade $http_upgrade; proxy_set_header Connection "upgrade";`

### 2. 添加节点

打开 `http://服务器:28473/admin.html`，输入管理令牌 → 「生成安装命令」，在节点服务器上执行：

```bash
curl -fsSL http://服务器:28473/install.sh | sudo sh -s -- --token <TOKEN>
```

卸载：`curl -fsSL http://服务器:28473/install.sh | sudo sh -s -- uninstall`

### 3. 开始测试

打开 `http://服务器:28473/`，输入目标即可。

## 文档

- [开发文档](docs/DEVELOPMENT.md)：架构、协议、API、安全设计、路线图
