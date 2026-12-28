package projects

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Handler 项目配置 HTTP 接口（薄层，业务在 Service）
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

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
