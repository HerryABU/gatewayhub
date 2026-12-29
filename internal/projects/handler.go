package projects

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"gatewayhub/internal/config"
)

// Handler 项目配置 HTTP 接口（薄层，业务在 Service）
type Handler struct {
	svc        *Service
	cfg        *config.Config
	configPath string
}

func NewHandler(svc *Service, cfg *config.Config, configPath string) *Handler {
	return &Handler{svc: svc, cfg: cfg, configPath: configPath}
}

func (h *Handler) ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *Handler) fail(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{"code": 3201, "message": msg})
}

func (h *Handler) List(c *gin.Context) {
	list, err := h.svc.List()
	if err != nil {
		h.fail(c, err.Error())
		return
	}
	h.ok(c, list)
}

func (h *Handler) Get(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, "无效的项目编号")
		return
	}
	p, err := h.svc.Get(uint(id))
	if err != nil {
		h.fail(c, "项目不存在")
		return
	}
	h.ok(c, p)
}

func (h *Handler) Save(c *gin.Context) {
	var p Project
	if err := c.ShouldBindJSON(&p); err != nil {
		h.fail(c, "请求参数错误: "+err.Error())
		return
	}
	saved, err := h.svc.Save(p)
	if err != nil {
		h.fail(c, err.Error())
		return
	}
	h.ok(c, saved)
}

func (h *Handler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, "无效的项目编号")
		return
	}
	if err := h.svc.Delete(uint(id)); err != nil {
		h.fail(c, err.Error())
		return
	}
	h.ok(c, gin.H{"deleted": id})
}

func (h *Handler) SetStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, "无效的项目编号")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, "请求参数错误")
		return
	}
	if err := h.svc.SetEnabled(uint(id), req.Enabled); err != nil {
		h.fail(c, err.Error())
		return
	}
	h.ok(c, gin.H{"id": id, "enabled": req.Enabled})
}

func (h *Handler) Reload(c *gin.Context) {
	if err := h.svc.Reload(); err != nil {
		h.fail(c, err.Error())
		return
	}
	h.ok(c, gin.H{"reloaded": true})
}

// Ports GET /api/projects/ports —— 查看聚合端口 / 反向代理端口
func (h *Handler) Ports(c *gin.Context) {
	h.ok(c, gin.H{
		"aggregation_port": h.cfg.Server.Port,
		"proxy_port":       h.cfg.Server.ProxyPort,
		"tls_port":         h.cfg.Server.TLSPort,
	})
}

// UpdatePorts PUT /api/projects/ports —— 修改双端口（写入 config.yaml，重启生效）
func (h *Handler) UpdatePorts(c *gin.Context) {
	var req struct {
		AggregationPort int `json:"aggregation_port"`
		ProxyPort       int `json:"proxy_port"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, "请求参数错误")
		return
	}
	if req.AggregationPort < 1 || req.AggregationPort > 65535 ||
		req.ProxyPort < 0 || req.ProxyPort > 65535 {
		h.fail(c, "聚合端口须在 1-65535，反向代理端口可为 0（关闭）或 1-65535")
		return
	}
	if req.ProxyPort > 0 && req.AggregationPort == req.ProxyPort {
		h.fail(c, "聚合端口与反向代理端口不能相同")
		return
	}
	h.cfg.Server.Port = req.AggregationPort
	h.cfg.Server.ProxyPort = req.ProxyPort
	if err := h.cfg.Save(h.configPath); err != nil {
		h.fail(c, "保存配置失败: "+err.Error())
		return
	}
	h.ok(c, gin.H{
		"aggregation_port": req.AggregationPort,
		"proxy_port":       req.ProxyPort,
		"restart_required": true,
	})
}
