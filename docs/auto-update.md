# GitHub Release 自动更新

GatewayHub 内置自更新管理器，直接到 GitHub 拉取 `HerryABU/gatewayhub` 最新 Release 中**与当前操作系统/架构匹配的单文件二进制**，校验 SHA256 后替换运行中的程序并重启，无需外部脚本或包管理器。

## 工作原理

1. 请求 `GET https://api.github.com/repos/HerryABU/gatewayhub/releases/latest`（支持 `GITHUB_TOKEN` 提额）。
2. 比较语义化版本号（忽略前导 `v` 与 `-beta` 等后缀）。
3. 按 `build-all.ps1` / `release.yml` 的命名规则挑选当前平台产物：

   | 平台 | 产物名 |
   | :--- | :--- |
   | Windows x64 | `gatewayhub-win-x64.exe` |
   | Windows ARM64 | `gatewayhub-win-arm64.exe` |
   | Linux x64 / ARM64 | `gatewayhub-linux-x64` / `gatewayhub-linux-arm64` |
   | macOS x64 / ARM64 | `gatewayhub-mac-x64` / `gatewayhub-mac-arm64` |

4. 下载到 `<exe>.update`，校验 `Content-Length` 与 SHA256（优先 `asset.digest`，其次 `checksums.txt`；`require_sha256: true` 时无校验值拒绝安装）。
5. 原子替换：`<exe>` → `<exe>.bak`，`<exe>.update` → `<exe>`（Windows 允许重命名运行中的 exe，不可直接覆盖）。
6. 优雅关闭 HTTP 服务后拉起新进程，Web 常驻不中断；失败可用 `.bak` 回滚。

## 四种形态

### Web 控制台
控制台 → **⬆️ 自动更新**：检查更新 / 下载并安装 / 立即重启 / 回滚，展示当前版本、最新版本、更新说明与 Release 链接。

### CLI
```bash
gatewayhub update check                 # 检查最新 Release
gatewayhub update install               # 下载、校验、替换（保留 .bak）
gatewayhub update install -restart      # 安装并立即重启
gatewayhub update status                # 查看状态
gatewayhub update rollback              # 回滚到 .bak
gatewayhub update restart               # 拉起新版本进程
```

### CUI / TUI
- CUI 菜单 `[8] 检查并安装 GitHub Release 更新`
- TUI 快捷键 `u`：检查、安装、重启

## 配置（`config.yaml`）

```yaml
updater:
  enabled: true          # 启动后台周期检查
  auto_check: true       # 启动后 15 秒立即检查一次
  auto_update: false     # 发现新版本时自动下载、替换并重启（默认关闭，按需开启）
  interval_hours: 6      # 检查周期
  repo: HerryABU/gatewayhub
  api_base: https://api.github.com
  require_sha256: false  # 要求 Release 提供 sha256 校验值
  # token: <GitHub Token> # 也可设置环境变量 GITHUB_TOKEN
```

> `go run` 开发模式会自动跳过自更新（无法替换临时编译产物）；后台自动更新只在编译后的单文件二进制中生效。
