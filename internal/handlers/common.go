package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gatewayhub/internal/backup"
	"gatewayhub/internal/config"
	"gatewayhub/internal/geo"
	"gatewayhub/internal/health"
	isoengine "gatewayhub/internal/isolation/engine"
	"gatewayhub/internal/proxy"
	"gatewayhub/internal/projects"
	"gatewayhub/internal/security"
	"gatewayhub/internal/stats"
	"gatewayhub/internal/unified"
	"gatewayhub/internal/updater"
)

// Handler 聚合各依赖，供所有 handler 使用
type Handler struct {
	DB         *gorm.DB
	Cfg        *config.Config
	ConfigPath string
	Proxy      *proxy.Manager
	Health     *health.Checker
	Geo        *geo.Resolver
	Stats      *stats.Writer
	Security   *security.Manager
	Backup     *backup.Manager
	// Iso 是路径隔离网关引擎（未启用时为 nil，路由逻辑自动跳过）
	Iso *isoengine.Engine
	// Unified 是 Nginx / Caddy / Traefik 统一配置引擎（Web 常驻，CLI/CUI/TUI 共享）
	Unified *unified.Engine
	// Updater 是 GitHub Release 自动更新管理器
	Updater *updater.Manager
	// Projects 是宝塔式傻瓜项目配置服务
	Projects *projects.Service
}

func (h *Handler) ok(c *gin.Context, data interface{}) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *Handler) okMsg(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": msg})
}

func (h *Handler) fail(c *gin.Context, code int, msg string) {
	c.JSON(http.StatusOK, gin.H{"code": code, "message": msg})
}

func (h *Handler) failStatus(c *gin.Context, httpCode, code int, msg string) {
	c.JSON(httpCode, gin.H{"code": code, "message": msg})
}
