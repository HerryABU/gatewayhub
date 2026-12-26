# 本地开发、构建与发布

## 开发模式

```bash
# 后端（默认监听 :8088）
go run main.go -config=config.yaml

# 前端（热更新，监听 :5173，代理 /api 到 :8088）
cd web && npm install && npm run dev
```

## 本地一键构建

```powershell
# 前端 + 全平台（win/linux/mac × 10 目标，产物在 release/）
powershell -ExecutionPolicy Bypass -File build-all.ps1

# 仅编译当前平台
powershell -ExecutionPolicy Bypass -File build-all.ps1 -Platforms windows

# 跳过前端构建（复用现有 web/dist）
.\build-all.ps1 -SkipFrontend
```

> `build-all.ps1` 自动：检测 go/npm/IP 库 → `npm run build` → 交叉编译（`CGO_ENABLED=0`，内嵌前端与 IP 库）→ 可选 UPX 压缩 → 汇总。旧产物自动备份为 `release.old/`。
> 数据库驱动 `glebarez/sqlite`（modernc 纯 Go 移植）不支持 `windows/386`、`windows/arm`、`linux/mips64`，已从目标列表排除。

手动编译单个：

```bash
cd web && npm install && npm run build && cd ..
go build -o gatewayhub .
```

> 前端产物 `web/dist` 不入库但被 `//go:embed all:web/dist` 引用，所以任何 `go build` 之前都必须先构建前端。

## 校验命令

```bash
go vet ./...
go test ./...
cd web && npm run build
```

CI（PR 与 `main` 推送）依次执行：`npm ci` + `vite build` + `go vet` + `go test` + 单平台编译（验证 `go:embed` 所需的前端产物齐全）。

## 发布（GitHub Actions）

多平台产物由 CI 自动构建，无需本地交叉编译：

1. 改版本号：`internal/handlers/settings.go` 的 `version`，并同步根目录 `README.md` 顶部的版本标记（`vX.Y.Z`）；
2. 推到 `main`；
3. 打开 **Actions → Release → Run workflow**，版本号留空即读取代码里的值，勾选「自动创建并推送 tag」。

工作流会依次：校验版本一致性 → 创建并推送 `v{版本}` tag → 构建前端 → 并行交叉编译 10 个平台 → 发布 Release 并附 `SHA256SUMS`。

也可以直接推 tag：`git tag v1.5.7 && git push origin v1.5.7`（把版本号换成当前版本）。

> 版本号一致性校验以 `internal/handlers/settings.go` 中的 `"version": "..."` 为准（见 `.github/workflows/release.yml`）；README 中的版本标记供人阅读，发布时应一并同步。功能提交不擅自顺延版本号，由独立的 `chore: 发布 vX.Y.Z` 提交统一维护。

历史版本记录见 [CHANGELOG.md](CHANGELOG.md)。
