# 宝塔式傻瓜项目配置

控制台 → **🧠 统一网关 → 傻瓜式配置** 提供宝塔面板式的项目列表：每个项目独立增改删启停，前置选择代理模式，无需手写任何 nginx / Caddy / Traefik 语法。

## 两种代理模式

| 模式 | 入口形式 | 编译目标 | 适用场景 |
| :--- | :--- | :--- | :--- |
| **路径式反向代理** | `/{转发名}/...` | `models.Route` + `proxy.Manager` | GatewayHub 特色：响应改写、运行期 shim、Cookie 隔离、第三方 SDK 适配、自动探测；后端零改配置挂子路径。单后端 |
| **经典反向代理** | `域名 + 路径` | `unified.Profile` + `unified.Engine` | Nginx/Caddy/Traefik 经典语义：多节点负载均衡（轮询/加权/最少连接/IP 哈希）、主动健康检查、限流、基础认证、IP 黑白名单、TLS、头改写 |

两模式可并存：经典项目合并为一份统一网关配置，路径项目同步为原生路由，保存即热加载；切换模式会自动清理旧产物，Web 常驻不中断。

## 表单分区

- **基础配置**：项目名、备注、启用开关；路径式填转发名，经典式填域名/监听/匹配类型/路径
- **后端与负载**：多后端节点（URL / 权重 / 备用）、负载策略、健康检查路径、超时、WebSocket、后端自签证书
- **TLS 证书**：证书/私钥文件路径、自动证书标记、强制 HTTPS（导出语法时生效）
- **高级选项**：路径剥离/追加、gzip、限流、基础认证、IP 黑白名单、请求/响应头、路径式自动探测与 Cookie 帽

## 接口（管理员 JWT）

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| GET | `/api/projects` | 项目列表 |
| GET | `/api/projects/:id` | 项目详情 |
| POST | `/api/projects` | 新建项目并热加载 |
| PUT | `/api/projects/:id` | 编辑项目并热加载 |
| DELETE | `/api/projects/:id` | 删除项目并清理生成产物 |
| PATCH | `/api/projects/:id/status` | 启用/停用 |
| POST | `/api/projects/reload` | 从数据库重新协调 |

## 代码结构

```
internal/projects/
├── model.go            # 项目/后端/TLS/选项结构
├── validate.go         # 配置校验
├── store.go            # 数据库 CRUD（models.Project）
├── compile_path.go     # 路径式 → models.Route
├── compile_classic.go  # 经典式 → unified.Profile
├── service.go          # 双运行时协调与热加载
└── handler.go          # 薄 HTTP 层
web/src/views/projects/
├── ProjectManager.vue  # 宝塔式项目列表
├── ProjectEditor.vue   # 模式选择 + 分区表单
└── utils.js            # 默认值与格式化
```
