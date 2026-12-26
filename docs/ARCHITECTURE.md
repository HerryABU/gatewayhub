# 架构与目录结构

## 顶层目录

```
gatewayhub/
├── main.go                 # 入口：加载配置、初始化组件、启动服务（内嵌前端+IP库）
├── cli.go                  # 离线运维命令（-archive / -pwd / -list）
├── config.yaml             # 配置文件（详见 CONFIG.md）
├── isolation.yaml          # 路径隔离网关服务表（详见 isolation-gateway.md）
├── build-all.ps1           # 一键自动化编译脚本（前端+全平台，详见 DEVELOPMENT.md）
├── internal/               # Go 后端
├── web/                    # Vue 3 前端
├── data/                   # 运行数据（数据库 + IP 库）
├── docs/                   # 文档（本目录）
└── 需求.md                 # 立项需求规格说明书
```

## 后端分层（`internal/`）

```
internal/
├── config/             # 配置加载与保存
├── database/           # 数据库初始化 + 示例数据（幂等，无演示日志）
├── models/             # GORM 数据模型
├── auth/               # bcrypt + JWT
├── router/             # 路由装配 + 中间件（安全/建站守卫/身份感知/CORS）
├── handlers/           # API 处理器
│   └── isolation/      #   路径隔离网关管理接口
├── proxy/              # 反向代理引擎（热加载，DB 路由）
│   └── rewrite/        #   HTML/CSS/JS 改写、运行期 shim、Cookie、ETag、CSP
├── isolation/          # 路径隔离网关（按职责分层，详见 isolation-gateway.md）
│   ├── config/         #   服务配置表：解析/校验/默认值/热加载
│   ├── matcher/        #   首段匹配（不猜测归属）
│   ├── forward/        #   转发路径与转发头（纯函数）
│   ├── cookie/         #   Cookie 帽子（脱帽/加帽/Path 收紧）
│   ├── respond/        #   Location 与 HTML-CSS 字面量改写
│   ├── metrics/        #   按服务指标 + 重定向循环检测
│   ├── breaker/        #   连续失败熔断
│   ├── diag/           #   分类诊断日志 + 变更审计
│   ├── probe/          #   模式探测
│   └── engine/         #   单循环执行器（拦截-修正-转发-修正）
├── autoconfig/         # 路由自动探测（AppID/OAuth/Cookie 帽子/WAF/桥接）
├── target/             # 目标地址解析与内外网判定
├── sessionjar/         # 会话桥接 Cookie Jar
├── reversesec/         # 外站安全适配（CORS/OAuth/WAF 探针）
├── hopguard/           # 自指/嵌套链跳数守卫
├── health/             # 健康检查（绿/橙/红）
├── stats/              # 异步日志写入（数据库统计）
├── accesslog/          # 访问日志落盘（含请求头，按天/小时）
├── logarchive/         # 分层归档（日 7z → 周/月 tar.gz → 年 tar.xz）
├── geo/                # ip2region 地理位置解析（内嵌+自动解包）
├── ua/                 # User-Agent 客户端画像
├── threat/             # 上下文攻击判定
├── leakguard/          # 响应泄露防护
├── security/           # 限流 / WAF / 黑白名单
├── migrate/            # 数据库迁移（SQLite↔MySQL）
└── backup/             # 备份（手动+定时）
```

## 前端分层（`web/src/`）

```
web/src/
├── main.js             # 入口：挂载 Vue、i18n、主题
├── base.js             # 部署根推导（import.meta.url，支持子路径部署）
├── api/index.js        # axios 封装与接口清单
├── router/index.js     # 前端路由 + 建站状态/登录守卫
├── store.js / theme.js # 登录态 / 明暗主题
├── styles/tech.css     # 全局科技风样式变量
├── i18n/               # 简体中文 / English 语言包
├── components/         # 通用组件（UptimeBar / MarkdownEditor / MarkdownView ...）
├── views/              # 页面（Home / Login / Dashboard / SetupWizard / 各管理页）
└── assets/             # 中国/世界地图 GeoJSON
```

## 请求处理链

`router.Setup(h, dist)` 构建 `http.Handler`，外层先做子路径部署前缀剥离，再进入 Gin：

1. 外层 `stripDeployPrefix`：仅当首段既非业务路由（含多级前缀首段）、亦非保留字（`api/assets/static/favicon`）且路径含第二段时剥离。
2. `requestLogger` + `gin.Recovery` + `corsMiddleware`：同源 CORS 与慢请求/5xx 日志。
3. `securityMiddleware`：限流、WAF、IP/API 黑白名单（建站向导路径豁免）。
4. `/api/*` 路由：建站向导（仅未完成时可访问且默认 localhost）→ 公开接口 → `requireConfigured` → `optionalAuth` 身份感知接口 → `jwtAuth` 管理员接口。
5. `NoRoute` 兜底（按优先级）：
   - 隔离服务越界归因（指标统计，不改变去向）
   - 官方域名入口 `MatchTargetHost` → 子域名命中 `MatchableHost` → 同源 Referer 前缀回退
   - `/api/*` 未命中 404
   - 未建站时仅提供向导 SPA
   - 路径隔离网关 `Iso.Matches(path)` → 动态路由 `Proxy.Matchable(path, host)` → 静态资源 / SPA 回退

详细机制见 [FEATURES.md](FEATURES.md) 与 [isolation-gateway.md](isolation-gateway.md)。
