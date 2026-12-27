package handlers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gatewayhub/internal/unified"
)

type unifiedParseReq struct {
	Format  string `json:"format"`
	Content string `json:"content"`
}

type unifiedApplyReq struct {
	Format  string          `json:"format"`
	Content string          `json:"content"`
	Name    string          `json:"name"`
	DryRun  bool            `json:"dry_run"`
	Profile *unified.Profile `json:"profile"`
}

// UnifiedStatus GET /api/unified/status
func (h *Handler) UnifiedStatus(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	h.ok(c, h.Unified.Status())
}

// UnifiedProfile GET /api/unified/profile
func (h *Handler) UnifiedProfile(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	p := h.Unified.Profile()
	h.ok(c, gin.H{
		"enabled": h.Unified.Enabled(),
		"profile": p,
		"summary": p.SimpleSummary(),
	})
}

// UnifiedParse POST /api/unified/parse —— 把 nginx / Caddy / Traefik 语法翻译为傻瓜式配置
func (h *Handler) UnifiedParse(c *gin.Context) {
	var req unifiedParseReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 400, "请求参数错误: "+err.Error())
		return
	}
	res, err := unified.Parse(req.Content, req.Format)
	if err != nil {
		h.fail(c, 3002, err.Error())
		return
	}
	h.ok(c, res)
}

// UnifiedApply POST /api/unified/apply —— 导入并应用，或直接保存编辑后的傻瓜式配置
func (h *Handler) UnifiedApply(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	var req unifiedApplyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 400, "请求参数错误: "+err.Error())
		return
	}
	var (
		p      unified.Profile
		format string
		source string
	)
	if req.Profile != nil {
		p = *req.Profile
		format = "simple"
	} else {
		res, err := unified.Parse(req.Content, req.Format)
		if err != nil {
			h.fail(c, 3002, err.Error())
			return
		}
		p, format, source = res.Profile, res.Report.Format, req.Content
	}
	if req.Name != "" {
		p.Name = req.Name
	}
	p.Normalize()
	if errs := p.Validate(); len(errs) > 0 {
		h.fail(c, 3003, "配置校验失败："+strings.Join(errs, "; "))
		return
	}
	if req.DryRun {
		h.ok(c, gin.H{"dry_run": true, "summary": p.SimpleSummary(), "profile": p})
		return
	}
	summary, err := h.Unified.Apply(p, format, source, true)
	if err != nil {
		h.fail(c, 3004, err.Error())
		return
	}
	h.ok(c, gin.H{"summary": summary, "profile": p})
}

// UnifiedDeactivate POST /api/unified/deactivate
func (h *Handler) UnifiedDeactivate(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	if err := h.Unified.Deactivate(); err != nil {
		h.fail(c, 3004, err.Error())
		return
	}
	h.okMsg(c, "已停用统一配置")
}

// UnifiedList GET /api/unified/list
func (h *Handler) UnifiedList(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	rows, err := unified.ListProfiles(h.Unified)
	if err != nil {
		h.fail(c, 3005, err.Error())
		return
	}
	h.ok(c, rows)
}

// UnifiedActivate POST /api/unified/activate/:id
func (h *Handler) UnifiedActivate(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, 400, "无效的配置编号")
		return
	}
	if err := unified.ActivateProfile(h.Unified, uint(id)); err != nil {
		h.fail(c, 3004, err.Error())
		return
	}
	h.okMsg(c, "已切换配置")
}

// UnifiedExport GET /api/unified/export?format=nginx|caddy|traefik|simple|json
func (h *Handler) UnifiedExport(c *gin.Context) {
	if h.Unified == nil {
		h.fail(c, 3001, "统一网关引擎未初始化")
		return
	}
	p := h.Unified.Profile()
	if idStr := c.Query("id"); idStr != "" {
		id, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil {
			h.fail(c, 400, "无效的配置编号")
			return
		}
		rec, err := unified.LoadProfileRecord(h.Unified, uint(id))
		if err != nil {
			h.fail(c, 3005, err.Error())
			return
		}
		if err := unified.UnmarshalProfile(rec.Config, &p); err != nil {
			h.fail(c, 3005, err.Error())
			return
		}
	}
	format := c.DefaultQuery("format", "simple")
	content, err := unified.Export(p, format)
	if err != nil {
		h.fail(c, 400, err.Error())
		return
	}
	h.ok(c, gin.H{"format": format, "content": content})
}
