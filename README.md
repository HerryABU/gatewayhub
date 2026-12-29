<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go" alt="Go">
  <img src="https://img.shields.io/badge/Vue-3.4-4FC08D?style=flat&logo=vuedotjs" alt="Vue">
  <img src="https://img.shields.io/badge/version-1.9.1-4F46E5?style=flat" alt="Version">
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-blue?style=flat" alt="Platform">
  <img src="https://img.shields.io/badge/license-AGPL%20v3-blue.svg" alt="License">
</p>

<h1 align="center">🔗 GatewayHub — 多应用聚合网关</h1>

<p align="center">
  <strong>一个端口 · 动态路由 · 下载即用 · 默认端口 8088</strong><br>
  轻量级、带管理界面、支持实时配置的统一接入网关
</p>

[![CI](https://github.com/HerryABU/gatewayhub/actions/workflows/ci.yml/badge.svg)](https://github.com/HerryABU/gatewayhub/actions/workflows/ci.yml)
[![Release](https://github.com/HerryABU/gatewayhub/actions/workflows/release.yml/badge.svg)](https://github.com/HerryABU/gatewayhub/actions/workflows/release.yml)

> 开源协议：GNU AGPL-3.0 · 后端 Go 1.26.12+ · 前端 Vue 3 + Vite + Element Plus + ECharts · **v1.9.1**

---

## ⚡ 为什么选 GatewayHub？

**一个二进制文件，下载即运行。** 前端、IP 库、管理界面全部内嵌；所有后端服务通过一个端口对外暴露，路径格式 `/{转发名}/...`，路由规则可实时增删改、无需重启。

| 对比 | 传统多服务部署 | GatewayHub |
| :--- | :--- | :--- |
| 入口 | 每个服务各占一个端口 | **统一 8088 端口** |
| 路由变更 | 改 Nginx 并 reload | 控制台增删改，**毫秒级热加载** |
| 后方改造 | 每个服务配 base path | 响应改写 + 运行期 shim，**后端零配置挂子路径** |
| 运维视图 | 分散在各服务 | 健康巡检 / 访问统计 / 地图 / 安全 / 备份一屏统管 |
| 平台 | 通常仅 x86 Linux | Windows / Linux / macOS 多平台产物 |

---

## ✨ 特性

> 下面按模块列出**能力名**；每条的具体参数、机制与边界条件见 [docs/FEATURES.md](docs/FEATURES.md)。

### 核心转发
- 🔀 **路径前缀反代**（多级最长前缀优先）、**子域名路由**（零重写纯透明）、**WebSocket 透传**
- 🧩 **嵌套自指链**（逐跳解包改写、ETag 隔离、跳数守卫 508）
- 🌐 **外部网站代理**（含 HTTPS、无引号属性改写、外站 SPA CORS 适配）
- 🔐 **第三方登录 SDK 适配**（回调前缀 / 回原站 / OAuth 域名映射 / 分层欺骗 / 严格 CSP nonce）
- 🛠️ **自动探测**（生产 AppID / Cookie 帽子 / WAF 规则 / 会话桥接全自动填充）
- 🪄 **响应改写与运行期 shim**（绝对改相对、挂载点改写、只补请求不改数据）
- 🛡️ **自签证书后端**、**WAF 探针 JS 透传**、**会话桥接 Cookie Jar**、**上游代理中转**
- 🧼 **通用删除能力**（`passthrough` / `response_strip`）、**SDK 内部路径兜底**、**路由热加载**

### 访客门户、友链与公告板
- 📊 **门户式首页**（监控面板风格服务列表 + 可用性心跳条 + 状态汇总）
- 🔗 **纯跳转友链**（不创建代理路由，含连通性检测与证书有效期）
- 📢 **网站公告板**（腾讯 Cherry Markdown 编辑器与渲染器、置顶/草稿、访客权限收敛）
- 🔒 **访客态权限收敛**（后台入口收敛到 `/login`、后端地址仅管理员可见）

### 统一网关引擎（Nginx / Caddy / Traefik 语法兼容）
- 🗂️ **宝塔式双端口项目面板**：聚合端口（8088，原功能）与反向代理端口（9080，新功能）物理隔离，各自独立项目列表，表单化配置后端/负载/证书/限流/认证，保存即热加载（详见 [docs/projects.md](docs/projects.md)）
- 🧠 **三语法吞并**：`nginx.conf` / `Caddyfile` / Traefik YAML·TOML·Docker labels 自动识别并翻译为同一份傻瓜式配置，纯 Go 运行时直接执行，无需外部 nginx / caddy / traefik 进程
- ⚖️ **完整转发能力**：Host/路径/正则/方法匹配、四策略负载均衡（轮询/加权/最少连接/IP 哈希）、被动熔断 + 主动健康检查 + backup、路径改写、重定向、静态站点与 SPA `try_files`、gzip、基础认证、令牌桶限流、IP 黑白名单、CORS、请求体上限、SNI 证书监听
- 🖥️ **Web / CLI / CUI / TUI 全形态**：Web 控制台常驻，终端 `gatewayhub unified ...` 与 `tui` / `cui` 改配置后 2 秒内自动热加载；可反向导出为三种语法
- 详见 [docs/unified-gateway.md](docs/unified-gateway.md)

### GitHub Release 自动更新
- ⬆️ **自更新**：从 GitHub 拉取当前平台最新单文件二进制，SHA256 校验后备份替换并优雅重启；Web / CLI / CUI / TUI 全形态可操作，支持后台周期检查与一键回滚
- 详见 [docs/auto-update.md](docs/auto-update.md)

### 路径隔离网关
- 🧱 **显式声明服务表**（`isolation.yaml`，首段精确匹配、三种模式、Cookie 帽子、熔断降级、越界归因、自环守卫）
- 详见 [docs/isolation-gateway.md](docs/isolation-gateway.md)

### 运维与安全
- 🩺 **健康检查**（绿/橙/红状态条）· 📈 **访问统计与地理位置**（中国/世界地图 + JSONL 日志落盘 + 分层归档）
- 🛡️ **DDoS/CC 限流 + WAF + IP/API 黑白名单** · 🕵️ **上下文攻击判定 + 响应泄露防护**
- 🧭 **一次性建站向导**（默认仅 localhost）· 🗄️ **数据库迁移与定时备份** · ⚖️ **合规说明** · 🌐 **中英文双语**

---

## 🛠 技术栈

| 层级 | 技术 |
| :--- | :--- |
| 后端 | Go 1.26 · Gin · GORM · `net/http/httputil.ReverseProxy` |
| 数据库 | SQLite（glebarez/sqlite，默认零配置） / MySQL 8.0（在线迁移） |
| 前端 | Vue 3.4 · Vite 5 · Element Plus · ECharts · 腾讯 Cherry Markdown（核心包） |
| 嵌入资源 | `web/dist` 与 `ip2region.xdb` 通过 `go:embed` 编译进单二进制 |
| 构建 | `build-all.ps1` 一键交叉编译 10 个平台 · GitHub Actions CI / Release |

---

## 📦 快速开始

```powershell
# 一键编译（前端 + 全平台二进制，产物在 release/）
powershell -ExecutionPolicy Bypass -File build-all.ps1

# 或仅编译当前平台
powershell -ExecutionPolicy Bypass -File build-all.ps1 -Platforms windows

# 手动编译单个（需先构建前端）
go build -o gatewayhub .
```

浏览器打开 `http://localhost:8088`，首次运行进入**建站向导**，按步骤配置站点名、管理员账号与数据库即可。重新体验向导：删除 `data/gateway.db` 后重启。

| 访问方式 | 示例 | 说明 |
| :--- | :--- | :--- |
| 路径前缀 | `http://localhost:8088/java-order/user` | 剥离 `/java-order` 转发，响应自动重写 |
| 子域名 | `http://java-order.localhost:8088/user` | Host 头命中，零重写纯透明（更快） |

---

## 📚 文档导航

| 想知道 | 去哪看 |
| :--- | :--- |
| 每个版本改了什么 | [docs/CHANGELOG.md](docs/CHANGELOG.md) |
| 功能细节、参数、边界条件 | [docs/FEATURES.md](docs/FEATURES.md) |
| 所有接口与权限收敛 | [docs/API.md](docs/API.md) |
| 配置项、部署、数据与日志、命令行运维 | [docs/CONFIG.md](docs/CONFIG.md) |
| 目录结构 / 分层约定 / 请求处理链 | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) |
| 本地开发 / 构建 / 测试 / 发版 | [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) |
| 路径隔离网关部署与运维 | [docs/isolation-gateway.md](docs/isolation-gateway.md) |
| Nginx / Caddy / Traefik 语法兼容与 CLI/CUI/TUI | [docs/unified-gateway.md](docs/unified-gateway.md) |
| 宝塔式项目配置（路径式/经典反代） | [docs/projects.md](docs/projects.md) |
| GitHub Release 自动更新与回滚 | [docs/auto-update.md](docs/auto-update.md) |
| 立项需求规格说明书 | [需求.md](需求.md) |

---

## 🧑‍💻 本地开发

```bash
# 后端（:8088）
go run main.go -config=config.yaml

# 前端（:5173，代理 /api 到 :8088）
cd web && npm install && npm run dev
```

构建矩阵、测试命令与发版流程见 [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)。

---

## 🌐 项目结构（顶层）

```
gatewayhub/
├── main.go / cli.go    # 服务入口 · 离线运维命令
├── config.yaml         # 配置文件
├── isolation.yaml      # 路径隔离网关服务表
├── build-all.ps1       # 一键构建脚本
├── internal/           # Go 后端（分层与职责见 docs/ARCHITECTURE.md）
├── web/                # Vue 3 前端
├── docs/               # 文档（本目录）
└── data/               # 运行数据（数据库 + IP 库）
```

---

## 📄 合规与版权

- 中国地图/世界地图边界数据符合国家测绘标准；地图功能仅做流量可视化，不采集、不公开展示单个访问者精确坐标。
- 本项目采用 **GNU AGPL-3.0** 协议开源（详见 `LICENSE`），第三方声明见 `THIRD_PARTY_NOTICES.md`；`data/ip2region.xdb` 版权归 [ip2region](https://gitee.com/lionsoul/ip2region) 项目所有。
