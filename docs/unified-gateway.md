# 统一网关引擎（Nginx / Caddy / Traefik 语法兼容）

GatewayHub 内嵌纯 Go 实现的统一网关引擎：把 **nginx.conf / Caddyfile / Traefik（YAML、TOML、JSON、Docker labels）** 三套异构语法解析为同一份「傻瓜式配置」，由网关自身直接执行，无需安装 nginx、caddy 或 traefik 任何外部进程。

Web 控制台常驻运行；CLI / CUI / TUI 修改配置写入共享数据库后，常驻 Web 进程在 **2 秒内自动热加载** 生效。

---

## 1. 三套语法 → 一份傻瓜式配置

| 能力 | Nginx | Caddy | Traefik | 统一模型 |
| :--- | :--- | :--- | :--- | :--- |
| 站点/域名 | `server` / `server_name` / `listen` | site block 地址 | `http.routers` + `entryPoints` | `Site{hosts, listen, tls}` |
| 路径匹配 | `location = / ^~ ~ ~*` | `handle` / `handle_path` / `@matcher` / 路径前缀 | `Host() && PathPrefix() && Method()` | `Rule.match{type, path, methods, headers, query, client_ips}` |
| 后端组 | `upstream` + `server weight/backup/down` | `reverse_proxy` 多地址 + `lb_policy` | `http.services.loadBalancer.servers` | `Upstream{strategy, servers[], health_check}` |
| 负载均衡 | `least_conn` / `ip_hash` / 轮询 | `lb_policy` | `sticky` | `round_robin` / `weighted` / `least_conn` / `ip_hash` |
| 健康检查 | `health_check` + `max_fails/fail_timeout` | `health_uri` / `health_interval` | `loadBalancer.healthCheck` | 主动探测 + 被动熔断 + backup 回退 |
| 转发与改写 | `proxy_pass` / `rewrite` / `proxy_set_header` | `reverse_proxy` / `rewrite` / `header_up` | `stripPrefix` / `addPrefix` / `replacePath` | `Rule.rewrite` + `HeaderOps` |
| 重定向 | `return 301/302` | `redir` | `redirectScheme` / `redirectRegex` | `Rule.redirect{url, code, regex, keep_path}` |
| 静态站点 | `root` / `index` / `try_files` / `expires` | `root` / `file_server` | — | `Rule.action=static` + `try_files` |
| 直接响应 | `return 200 "text"` | `respond` | — | `Rule.action=respond/deny` |
| 基础认证 | `auth_basic` / `auth_basic_user_file` | `basic_auth` | `basicAuth` | `Middleware{type=basic_auth}`（支持 bcrypt / `{SHA}` / 明文） |
| 限流 | `limit_req_zone` / `limit_req` | `rate_limit` | `rateLimit` | `Middleware{type=rate_limit}`（令牌桶，按 IP/Host/Path） |
| IP 黑白名单 | `allow` / `deny` | `remote_ip` | `ipAllowList` / `ipDenyList` | `Middleware{type=ip_allow / ip_deny}` |
| CORS | `add_header` | `header` | `headers.customResponseHeaders` | `Middleware{type=cors}` |
| 压缩与体积 | `gzip on` / `client_max_body_size` | `encode` / `request_body.max_size` | `compress` / `buffering.maxRequestBodyBytes` | `Globals.gzip` + `Middleware{type=body_limit}` |
| TLS | `ssl_certificate` / `ssl_certificate_key` | `tls <cert> <key>` | `routers.*.tls.certFile/keyFile` | `Site.tls{cert_file, key_file, auto}` |

解析后会输出**翻译报告**（已翻译指令、未识别指令、警告）和**人类可读的傻瓜式摘要**，方便逐项核对。未识别的指令不会静默丢弃，而是明确列出。

> 边界：Caddy 自动 HTTPS / Traefik `certResolver` 依赖公网 ACME 申请，单文件离线模式不会私自申请证书，请配置 `cert_file`/`key_file` 或由前置代理终止 TLS；Nginx 四层 `stream`（TCP/UDP）暂不支持。

---

## 2. 全形态操作（Web / CLI / CUI / TUI）

### Web（常驻）
控制台 → **🧠 统一网关**：粘贴任意语法 →「翻译成傻瓜式配置」→「一键应用并热加载」；支持可视化站点/规则表、JSON 编辑、反向导出和运行时上游健康状态。

### CLI（无需 WebUI）
```bash
# 别名：gatewayhub ngx ...
gatewayhub unified parse   -file /etc/nginx/nginx.conf          # 只翻译预览，不写库
gatewayhub unified validate -file Caddyfile                     # 校验引用完整性
gatewayhub unified import  -file Caddyfile -apply               # 导入并启用
gatewayhub unified import  -file traefik.yaml                   # 保存为草稿
gatewayhub unified list                                        # 列出草稿与生效配置
gatewayhub unified apply   -id 2                                # 切换启用草稿
gatewayhub unified show                                        # 查看当前傻瓜式配置
gatewayhub unified export  -format traefik -file traefik.yaml   # 反向导出
gatewayhub unified status                                      # 运行时指标 + 上游健康
gatewayhub unified deactivate                                  # 停用，回落原生路由
```
支持 `-format auto|nginx|caddy|traefik`、`-text "..."`、`-json`、`-dry-run`、`-config <path>`。也可通过标准输入管道：`cat nginx.conf | gatewayhub ngx parse`。

### CUI（编号菜单字符终端，SSH / 脚本友好）
```bash
gatewayhub unified cui
```
编号菜单完成导入、查看、启用、导出、状态、停用与 `[7] 搜索配置`，逐步问答，适合无图形终端与远程运维。

### TUI（全屏键盘终端界面）
```bash
gatewayhub unified tui
```
真实 TTY 下自动启用 raw 模式与备用屏幕：
- `/`（或 `f`）：**全文搜索**，可搜站点名、域名、路径、上游、中间件、请求/响应头；`Esc` 或 `c` 清除
- `↑` / `↓` / `j` / `k`：切换站点，右侧实时显示规则与上游（命中关键词高亮）
- `i`：导入并翻译；`a`：启用已存草稿；`e`：导出
- `s`：运行时状态；`d`：停用；`r`：刷新；`q`：退出

---

## 3. 与 GatewayHub 原生路由的关系

统一引擎独占 **`server.proxy_port`（默认 9080）** 反向代理端口，与 `server.port`（默认 8088）聚合端口物理隔离：聚合端口仍走 GatewayHub 原生链路（子路径前缀剥离 → Gin → 反代 → SPA），反向代理端口直接交给统一引擎，catch-all 站点也不会干扰管理界面。

- **Web 常驻保护**：两端口物理分离，无需在统一引擎里为管理 API 做路径让位；聚合端口的控制台、门户与运维功能完全不受经典反代规则影响。
- **热加载共享**：`unified_profiles` 表持久化生效配置，CLI / CUI / TUI / Web 共用同一份；常驻进程 2 秒轮询版本变化并热编译，无需重启。
- **TLS 监听**：`config.yaml` 设置 `server.tls_port`（如 `8443`）后，从统一配置中的证书文件加载 SNI 证书并额外启动 HTTPS 监听。

---

## 4. 管理 API（均需管理员 JWT）

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| GET | `/api/unified/status` | 运行时指标与上游健康 |
| GET | `/api/unified/profile` | 当前配置 + 傻瓜式摘要 |
| POST | `/api/unified/parse` | `{format, content}` → 翻译报告 + Profile |
| POST | `/api/unified/apply` | `{format, content}` 或 `{profile}` + `dry_run` → 校验并热加载 |
| POST | `/api/unified/deactivate` | 停用 |
| GET | `/api/unified/list` | 已保存配置列表 |
| POST | `/api/unified/activate/:id` | 启用指定配置 |
| GET | `/api/unified/export?format=nginx\|caddy\|traefik\|simple\|json` | 反向导出 |

---

## 5. 示例：Nginx → 傻瓜式配置

```nginx
http {
  upstream app_pool {
    least_conn;
    server 127.0.0.1:9001 weight=3 max_fails=2 fail_timeout=10s;
    server 127.0.0.1:9002 backup;
  }
  limit_req_zone $binary_remote_addr zone=api:10m rate=10r/s;
  server {
    listen 8080;
    server_name app.example.com;
    location /api/ {
      limit_req zone=api burst=20 nodelay;
      proxy_pass http://app_pool;
      add_header X-Gateway GatewayHub always;
    }
    location / {
      root /var/www/app;
      try_files $uri $uri/ /index.html;
    }
  }
}
```

翻译结果：
```text
站点 1 个 · 上游 1 组 · 规则 2 条 · 中间件 1 个

【app.example.com】监听 :8080 · 域名 app.example.com
  /api/ → 转发 app_pool
  / → 静态目录 /var/www/app
上游 app_pool（least_conn）：http://127.0.0.1:9001, http://127.0.0.1:9002
```
