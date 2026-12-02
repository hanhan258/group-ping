# group-ping 开发文档

> 分布式聚合 Ping 服务：在 Web 端输入 IP / 域名，由所有接入的测速节点同时发起延迟测试，结果实时回传展示。

## 1. 目标

| 目标 | 说明 |
|---|---|
| 多节点聚合测试 | 一次请求，全部（或选中的）节点并发执行 ICMP Ping / TCP Ping |
| 实时展示 | 每个节点每一次探测结果实时推送到浏览器 |
| 极简加节点 | 后台生成一条命令，在服务器上粘贴执行即上线 |
| 免填信息 | 节点地区、运营商、ASN 根据出口 IP 自动识别并命名 |
| 安全 | 防滥用（限频、限次数）、禁止探测内网、Agent 只执行固定类型任务 |
| 易部署 | 中心服务与 Agent 均为单个 Go 二进制，前端内嵌，无外部依赖 |

## 2. 总体架构

```mermaid
flowchart LR
    B[浏览器] -- "HTTP + SSE" --> S[group-ping-server]
    Admin[管理后台] -- "HTTP + Admin Token" --> S
    A1[Agent] -- "WebSocket 长连接 (Agent 主动连接)" --> S
    A2[Agent] -- "WebSocket" --> S
    A3[Agent] -- "WebSocket" --> S
    S -- "查询出口IP归属" --> G[(ip-api.com)]
    S -- "持久化" --> D[(data/state.json)]
```

- **Agent 主动连接 Server**：Agent 无需开放入站端口，NAT / 家宽机器都能接入；连接状态即在线状态。
- **Server** 负责：节点注册与鉴权、任务分发、结果汇聚与 SSE 推送、管理 API、托管安装脚本与 Agent 二进制。
- **前端** 为原生 HTML/JS，通过 `go:embed` 打包进 Server 二进制。

## 3. 目录结构

```
cmd/
  server/        中心服务入口
  agent/         Agent 入口（run / register 子命令）
internal/
  protocol/      Server <-> Agent 消息定义（双方共用）
  netutil/       目标校验（禁止私有/保留地址）
  version/       版本号
  agent/         Agent 实现：连接、重连、执行 ping / tcping
  server/        Server 实现：store、hub、api、geo、限流
web/
  static/        前端静态文件（embed）
  install.sh     一键安装脚本模板（由 Server 渲染后下发，POSIX sh）
  embed.go
scripts/
  build.ps1      交叉编译（Windows）
Makefile         交叉编译（Linux / macOS）
Dockerfile       Server 镜像（内含全部平台 Agent）
Dockerfile.agent Agent 镜像
.github/         CI：测试、构建、Release、推送 ghcr.io 镜像
dist/            编译产物，Server 通过 /download/ 对外提供
docs/            文档
```

## 4. 节点接入流程

```mermaid
sequenceDiagram
    participant Admin as 管理员
    participant S as Server
    participant N as 新服务器
    Admin->>S: 创建注册令牌 (一次性 / 共享)
    S-->>Admin: 安装命令 curl .../install.sh | sudo sh -s -- --token T
    Admin->>N: 粘贴执行
    N->>S: GET /install.sh  →  下载 /download/group-ping-agent-linux-ARCH
    N->>S: POST /api/agent/register {token, hostname, os, arch}
    S-->>N: {node_id, secret}  (写入 /etc/group-ping/agent.json)
    N->>S: WebSocket /api/agent/ws (Bearer node_id:secret)
    S->>S: 根据出口 IP 识别地区/运营商, 自动命名
    S-->>Admin: 节点在线
```

### 4.1 注册令牌
| 类型 | 行为 |
|---|---|
| `once` 一次性 | 注册成功一次后失效 |
| `shared` 共享 | 可多次使用，可设置 `max_uses` 与过期时间，适合批量部署 |

令牌可附带默认标签（如 `group=aliyun`），注册的节点自动继承。
每个节点注册后获得**独立的 secret**，令牌失效不影响已注册节点；后台可单独吊销（删除）节点。

### 4.2 自动识别
节点首次连接时，Server 以 WebSocket 连接的远端 IP（可信反代时取 `X-Forwarded-For`）查询 ip-api.com，得到国家/城市/经纬度/ISP/ASN，节点名默认生成为 `CC-City-ISP-NN`，可在后台修改。

### 4.3 部署形态
- 一键脚本（systemd / OpenRC）
- Docker：`docker run -d --net=host --cap-add=NET_RAW -v group-ping:/etc/group-ping -e GP_SERVER=URL -e GP_TOKEN=T ghcr.io/hanhan258/group-ping-agent`
- 手动：`group-ping-agent register --server URL --token T && group-ping-agent run`

## 5. 通信协议

### 5.1 Server ↔ Agent（WebSocket，JSON 文本帧）

统一信封：`{"type": "...", ...}`

| 方向 | type | 字段 |
|---|---|---|
| A→S | `hello` | `version, os, arch, hostname, ipv6` |
| S→A | `welcome` | `node_id, name` |
| S→A | `task` | `id, kind(ping/tcping), target, count, interval_ms, timeout_ms, port, ip_version` |
| A→S | `result` | `id, seq, ip, rtt_ms, ttl, timeout, error` |
| A→S | `done` | `id, ip, sent, recv, loss, min, avg, max, stddev, error` |

心跳使用 WebSocket 原生 ping/pong（30s），断线后 Agent 指数退避重连（1s → 60s）。

### 5.2 浏览器 ↔ Server

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/nodes` | 公开节点列表（不含敏感信息） |
| GET | `/api/measure?target=&kind=&count=&port=&nodes=` | **SSE**：发起测试并实时推送事件 |
| GET | `/install.sh` | 渲染后的安装脚本 |
| GET | `/download/{file}` | Agent 二进制 |
| POST | `/api/agent/register` | Agent 注册 |
| GET | `/api/agent/ws` | Agent WebSocket |

SSE 事件：`start`（任务信息与节点列表）、`result`、`done`、`node_error`、`end`。

### 5.3 管理 API（Header: `Authorization: Bearer <ADMIN_TOKEN>`）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/nodes` | 全部节点详情 |
| PATCH | `/api/admin/nodes/{id}` | 修改 `name / enabled / tags` |
| DELETE | `/api/admin/nodes/{id}` | 删除并断开节点 |
| GET | `/api/admin/tokens` | 注册令牌列表 |
| POST | `/api/admin/tokens` | 创建令牌 `{type, note, max_uses, expires_hours, tags}` |
| DELETE | `/api/admin/tokens/{id}` | 删除令牌 |

## 6. 安全设计

1. **目标校验**：拒绝私有、回环、链路本地、组播、CGNAT、保留地址。Server 对域名先解析再校验；Agent 在本地解析后**再次校验**（防 DNS rebinding）。
2. **限频**：按客户端 IP 令牌桶限流（默认每分钟 10 次测试），`count` 最大 10，`timeout` 上限 5s。
3. **Agent 最小权限**：只接受 `ping` / `tcping` 两种任务，参数在 Agent 侧再次裁剪，绝不执行任意命令。
4. **鉴权**：Agent 使用 `node_id:secret`（secret 仅存 SHA-256 哈希）；管理 API 使用 Admin Token。
5. **传输**：生产环境应在 Server 前加 HTTPS（Caddy / Nginx），Agent 使用 `wss://`。

## 7. 配置

Server（命令行参数或环境变量）：

| 参数 | 环境变量 | 默认 | 说明 |
|---|---|---|---|
| `-listen` | `GP_LISTEN` | `:28473` | 监听地址 |
| `-public-url` | `GP_PUBLIC_URL` | 按请求推断 | 安装命令中使用的外部地址 |
| `-admin-token` | `GP_ADMIN_TOKEN` | 首次启动随机生成并打印 | 管理令牌 |
| `-data` | `GP_DATA` | `data` | 数据目录 |
| `-dist` | `GP_DIST` | `dist` | Agent 二进制目录 |
| `-trust-proxy` | `GP_TRUST_PROXY` | `false` | 是否信任 `X-Forwarded-For` |
| `-geo` | `GP_GEO` | `true` | 是否自动查询 IP 归属 |
| `-local-node` | `GP_LOCAL_NODE` | `true` | 是否默认启用内置本机测速节点 |
| `-rate` | `GP_RATE` | `10` | 每 IP 每分钟测试次数 |

Agent 配置文件 `/etc/group-ping/agent.json`：`{"server": "...", "node_id": "...", "secret": "..."}`

## 8. 构建与运行

```bash
# 交叉编译全部 Agent + Server 到 dist/
make            # Linux / macOS
./scripts/build.ps1   # Windows

# 启动 Server
./dist/group-ping-server -listen :28473 -public-url http://your-host:28473

# 本地启动 Agent（开发调试）
go run ./cmd/agent register -server http://127.0.0.1:28473 -token <TOKEN> -config ./agent.json
go run ./cmd/agent run -config ./agent.json
```

ICMP 权限：
- Linux 下以 root 运行（systemd 默认）使用原始套接字；非 root 时使用非特权 ICMP（需 `sysctl net.ipv4.ping_group_range="0 2147483647"`）或 `setcap cap_net_raw+ep`。
- Windows 下 IPv4 使用系统 `IcmpSendEcho` API，**无需管理员权限**；IPv6 回退到原始套接字（需管理员）。

> 注意：若服务端所在机器使用了代理软件的 Fake-IP DNS（域名解析到 198.18.x.x 等），域名目标会被安全校验拒绝，这是预期行为。

## 9. 路线图

- [x] **M1 MVP**：Agent / Server / 实时 Ping / TCP Ping / 一键安装 / 注册令牌 / 自动识别 / 管理后台
- [x] **M2 运维**：默认内置本机节点、Agent 在线升级（SHA-256 校验、单节点/全量）、掉线与恢复告警 Webhook（飞书/钉钉/企微/Discord/通用）、Docker 镜像
- [x] **M3 能力**：HTTP/HTTPS 测速（状态码 + DNS/TCP/TLS/TTFB 细分）、DNS 解析对比、零依赖内置延迟分布地图（MTR / Traceroute 待后续迭代）
- [ ] **M4 社区**：用户体系、节点归属与共享策略、贡献排行榜
- [ ] **M5 监控**：定时任务 + 时序库（VictoriaMetrics）+ 延迟曲线（SmokePing 风格）
