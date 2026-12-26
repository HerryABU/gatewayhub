# API 接口

> 路由装配见 `internal/router/router.go`，处理器见 `internal/handlers/`。

## 通用约定

- **认证方式**：`Authorization: Bearer <jwt>`；登录与刷新见 `/api/auth/login`、`/api/auth/refresh`。
- **响应格式**：统一 `{code, message, data}`；`code = 0` 表示成功，非 0 为业务错误码（如 `1001` 参数校验失败、`1005` 资源不存在、`1005 unauthorized` 在 HTTP 401 时表示未登录）。
- **权限层级**：
  - **公开**：无需登录即可访问（建站向导接口另受 `setup.allow_remote` 的 localhost 限制）。
  - **已建站（身份感知）**：需完成建站向导；带有效 JWT 与不带 JWT 时返回内容不同（如 `/api/routes`、`/api/announcements` 的管理员视角包含草稿/停用路由与后端地址）。
  - **管理员**：需完成建站向导且携带有效 JWT，否则 401。

## 接口一览

| 分组 | 接口 | 权限 |
| :--- | :--- | :--- |
| 建站向导 | `GET /api/setup/status` `POST /api/setup/configure` | 公开（默认仅 localhost，完成后永久 404） |
| 设置 | `GET /api/settings` `PUT /api/settings` | 读公开 / 写管理员 |
| 认证 | `POST /api/auth/login` `POST /api/auth/refresh` `PUT /api/auth/password` | 前两者已建站 / 改密管理员 |
| 路由 | `GET /api/routes` | 已建站（按身份过滤） |
| 路由管理 | `POST /api/routes` `PUT /api/routes/:prefix` `DELETE /api/routes/:prefix` `PATCH /api/routes/:prefix/status` | 管理员 |
| 友链 | `GET /api/friend-links` `GET /api/friend-links/check` | 公开 |
| 友链管理 | `POST /api/friend-links` `PUT /api/friend-links/:id` `DELETE /api/friend-links/:id` | 管理员 |
| 网站公告板 | `GET /api/announcements` `GET /api/announcements/:id` | 已建站（访客仅已发布，管理员含草稿） |
| 公告管理 | `POST /api/announcements` `PUT /api/announcements/:id` `PATCH /api/announcements/:id` `DELETE /api/announcements/:id` | 管理员 |
| 路径隔离网关 | `GET /api/isolation/services` `GET /api/isolation/metrics` `GET /api/isolation/audit` `PATCH /api/isolation/services/:name/mode` `POST /api/isolation/reload` `POST /api/isolation/probe` | 管理员 |
| 统计 | `GET /api/stats/overview` `GET /api/stats/routes` `GET /api/stats/trend` `GET /api/stats/geo` `POST /api/stats/cleanup` | 管理员 |
| 访问日志 | `GET /api/logs` `GET /api/logs/facets` `GET /api/logs/summary` | 管理员 |
| 健康 | `GET /api/health` `POST /api/health/check` | 管理员 |
| 安全 | `GET/POST /api/security/ips` `DELETE /api/security/ips/:id` `GET/POST /api/security/apis` `DELETE /api/security/apis/:id` | 管理员 |
| 迁移 | `GET /api/migrate/info` `POST /api/migrate/test` `POST /api/migrate/run` | 管理员 |
| 备份 | `POST /api/backup` `GET /api/backup/list` `GET /api/backup/download` `DELETE /api/backup/:id` | 管理员 |
| 合规 | `GET /api/compliance` | 公开 |

## 身份感知接口的收敛规则

| 接口 | 访客（无 JWT） | 管理员（有效 JWT） |
| :--- | :--- | :--- |
| `GET /api/routes` | 仅 `status=active` 的路由，且 `target` 置空 | 全部路由（含 inactive 与 target） |
| `GET /api/announcements` | 仅 `published=true` | 全部（含草稿） |
| `GET /api/announcements/:id` | 仅 `published=true`，草稿返回 1005 | 可读取任意公告 |

## 安全中间件

所有 `/api/*` 经过统一安全中间件（建站向导路径豁免）：DDoS/CC 令牌桶限流、IP 黑白名单、API 路径黑白名单、解码后的 URL/查询参数/请求体 WAF 检测；同源 CORS 校验（仅允许同源或本机同端口 localhost/127.0.0.1 互换）。配置见 [CONFIG.md](CONFIG.md)。
