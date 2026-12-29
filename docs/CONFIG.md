# 配置、部署与运维

## 默认配置

| 项 | 值 |
| :--- | :--- |
| 聚合端口 | `8088`（路径式反代 + 控制台 + 门户 + 运维，`config.yaml` 可改） |
| 反向代理端口 | `9080`（经典反向代理独立监听，`0` 关闭；与聚合端口物理隔离） |
| 数据库 | SQLite（默认 `data/gateway.db`，可迁移到 MySQL） |
| 默认管理员 | 建站向导中自定义（示例默认 `admin / admin123`） |

## 关键配置（config.yaml）

```yaml
server:
  host: "0.0.0.0"
  port: 8088               # 聚合端口：原 GatewayHub 功能
  proxy_port: 9080         # 反向代理端口：经典域名/路径站点（0=关闭）
  base_domain: "localhost" # 子域名后缀（空则禁用子域名路由）
  max_hops: 5             # 自指/嵌套链式转发的跳数上限，超过返回 508（<=0 用默认 5）

database:
  driver: sqlite
  dsn: data/gateway.db    # 数据库放 data/ 目录

geo:
  enabled: true
  db_path: data/ip2region.xdb  # 缺失时从二进制自动解包

access_log:                # 访问日志落盘（与 NVS 同构：类别/天/小时，JSONL）
  enabled: true
  dir: log                # 根目录 → log/requests/<date>/<HH>.log
  body: true              # 记录请求体片段（≤64KB；multipart 只记占位符）
  redact_sensitive: false # true 时落盘前脱敏 Cookie/Authorization/token 类字段（生产建议开）
  archive:                # 分层归档：日 7z → 周/月 tar.gz → 年 tar.xz
    enabled: true
    dir: ""               # 空则 {dir}/archive
    interval: 24h

security:                 # 安全防护
  enabled: true
  rate_limit: 100         # 每 IP 每秒请求数
  burst: 200              # 突发峰值
  ban_threshold: 5        # 连续超限 N 次封禁
  ban_duration: 300       # 封禁时长（秒）
  waf_enabled: true       # SQL/XSS 拦截
  waf_body_max: 524288    # WAF 请求体扫描上限（字节），超限跳过扫描

backup:
  enabled: true
  dir: "backups"
  interval: "24h"         # 定时备份间隔
  retain: 30              # 保留最近 N 份

setup:
  allow_remote: false     # 建站向导是否允许远程访问（默认仅 localhost）

isolation:                # 路径隔离网关（服务表在 isolation.yaml）
  enabled: true
  file: isolation.yaml
  watch: true             # 文件变更热加载
  watch_interval: 5
  audit_file: logs/isolation-audit.log
  trust_proxies: false    # 前面有可信反代才设 true（否则忽略客户端自带的转发头）

health_check:
  interval: 30
  slow_threshold: 1000    # 超过该毫秒判定为「降级」(橙)

stats:
  retain_days: 180        # 日志留存 6 个月（网络安全法第 23 条）
```

## 两种访问方式

| 方式 | 示例 | 说明 |
| :--- | :--- | :--- |
| 路径前缀 | `http://localhost:8088/java-order/user` | 剥离 `/java-order` 转发，响应内容自动重写 |
| 子域名 | `http://java-order.localhost:8088/user` | Host 头命中，零重写纯透明（更快） |

> 子域名默认基于 `localhost`（现代浏览器会直接把 `*.localhost` 解析到 `127.0.0.1`，无需改 hosts）。可经 `server.base_domain` 换成自己的域名。

## 子路径部署（自建反向代理 `/{name}/` → 网关）

网关自身可挂在任意反向代理子路径下，前缀由反代决定、**严禁硬编码**（`{name}` 仅为示例）：

- **前端**：构建产物全部使用相对路径（`base: './'`），运行时通过 `import.meta.url` 动态推导部署根，API 请求、前端路由、业务链接自动带上当前前缀；无前缀部署时自动退化为 `/`。
- **后端**：请求进入时「智能剥离」首段部署前缀——仅当首段既非业务路由（含多级前缀首段）、亦非保留字（`api/assets/static/favicon`）且路径含第二段时才剥离，因此网关 UI、API、静态资源以及**嵌套的业务路由**（`/{name}/java-order/...`）在任意帽子下都能工作。

```nginx
# nginx 示例：https://example.com/gw/ → http://127.0.0.1:8088/（剥离前缀）
location /gw/ {
    proxy_pass http://127.0.0.1:8088/;          # 末尾 / 表示剥离 /gw 前缀
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;     # WebSocket
    proxy_set_header Connection "upgrade";
}
```

也可配置**透传前缀**（`proxy_pass http://127.0.0.1:8088;` 不带末尾 `/`），网关会自动识别并剥离首段部署前缀。

## 数据与日志目录（单文件分发）

- **IP 库已嵌入二进制**：`ip2region.xdb`（11MB）编译进 `gatewayhub.exe`，运行时若 `data/ip2region.xdb` 缺失会自动解包；已存在（如用户自定义更新）则原样保留。
- **数据库**：默认 `data/gateway.db`，目录不存在时自动创建。
- **访问日志（与 NVS 同构）**：默认 `log/`，按 `类别 / 天 / 小时` 组织，每行一条 JSON（JSONL）：
  ```
  log/requests/2026-11-22/15.log      # 访问日志
  log/database/2026-11-22/15.log      # 预留：数据库日志（同一条归档链）
  log/rewrite/2026-11-22/15.log       # 改写审计：命中数、完整前缀链、跳过原因
  log/archive/daily|weekly|monthly|yearly/
  ```
  字段与 NVS 的 `log/requests/<date>/<HH>.log` 完全对齐：`timestamp`（`2006-01-02 15:04:05`）、`user_id`（网关恒 0）、`method`、`path`、`query`、`ip`、`ua`、`status`、`size`、`latency`、`headers`、`body`；网关另加 `route_prefix`（命中的服务）与 `kind`（`path` / `subdomain` / `isolation`）。

  隔离网关（`/openlist/` 这类）与普通反代**共用同一个写入器**，未匹配 404、服务禁用、熔断降级也会记一条，日志不再有缺口。

- **改写审计**：每次 `html/css/js` 改写命中、或因超限/编码不支持而跳过，都会在 `log/rewrite/` 落一条，字段含 `rewrite_hits / rewrite_chain / rewrite_kind / rewrite_skip / rewrite_status`。多层嵌套链下每一跳各记一条、`rewrite_chain` 是完整对外前缀，可直接核对「谁在什么时候被改成了什么」。该类别共用同一条分层归档链。

- **日志分层归档（对齐 NVS 的 logarchive）**：日包 7z → 周包 tar.gz → 月包 tar.gz → 年包 tar.xz，启动即跑一次、之后按 `access_log.archive.interval`（默认 24h）循环；幂等（产物比源新则跳过），缺 7z 时日包自动降级为纯 Go tar.gz。也可手动触发：

  ```bash
  gatewayhub.exe -archive       # 只归档一轮后退出，适合放进系统计划任务
  ```

- 相关开关：`access_log.enabled` / `access_log.dir` / `access_log.body` / `access_log.redact_sensitive` / `access_log.archive.*`。
- 地图 GeoJSON（中国/世界）已随前端产物内嵌进二进制。

## 命令行运维开关（离线执行，启动即退）

与 `-archive` 一样，加载配置/数据库后执行一次即退出，不启 HTTP 服务、不触发后台任务。需要能读到本机 `config.yaml` 与数据库——这本身就是本机管理权限的证明。

```bash
gatewayhub.exe -pwd                 # 交互式强制重置管理员密码（提示两次输入，无需旧密码）
gatewayhub.exe -pwd NewPass2026     # 直接强制重置管理员密码（新密码至少 6 位）
gatewayhub.exe -list                # 实时探测并列出所有已启用服务的在线状态/延迟/后端
gatewayhub.exe -config other.yaml -list   # 指定配置文件
```

- `-pwd` 用于**忘记密码被锁在门外**时从本机恢复访问，刻意不校验旧密码；仍要求新密码 ≥6 位、两次输入一致，bcrypt 加密后写库。
- `-list` 实时探测（HTTP(S) GET 失败回退 TCP 拨号，并发上限 12、整体 30 秒超时），不读历史健康缓存，所以命令行结果就是当下状态。
- 三个开关可组合使用（如 `-pwd xxx -list`：先改密再列服务）。
