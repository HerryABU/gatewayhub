package handlers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gatewayhub/internal/models"
)

// LogQuery 是访问日志列表的筛选条件。
type LogQuery struct {
	RoutePrefix string
	ThreatLevel string // ""/可疑/攻击
	OS          string
	Browser     string
	Device      string
	LeakOnly    bool
	IP          string
	Page        int
	PageSize    int
}

// ListLogs GET /api/logs —— 访问日志（含客户端指纹、威胁判定、流量、泄露处置）。
// 支持按路由/威胁等级/系统/浏览器/设备/IP 筛选与分页，供管理台展示。
func (h *Handler) ListLogs(c *gin.Context) {
	q := LogQuery{
		RoutePrefix: strings.TrimSpace(c.Query("route")),
		ThreatLevel: strings.TrimSpace(c.Query("threat")),
		OS:          strings.TrimSpace(c.Query("os")),
		Browser:     strings.TrimSpace(c.Query("browser")),
		Device:      strings.TrimSpace(c.Query("device")),
		IP:          strings.TrimSpace(c.Query("ip")),
		LeakOnly:    c.Query("leak") == "1",
	}
	q.Page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	q.PageSize, _ = strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 200 {
		q.PageSize = 50
	}

	tx := h.DB.Model(&models.AccessLog{})
	if q.RoutePrefix != "" {
		tx = tx.Where("route_prefix = ?", q.RoutePrefix)
	}
	if q.ThreatLevel != "" {
		if q.ThreatLevel == "none" {
			tx = tx.Where("threat_level = '' OR threat_level IS NULL")
		} else {
			tx = tx.Where("threat_level = ?", q.ThreatLevel)
		}
	}
	if q.OS != "" {
		tx = tx.Where("os = ?", q.OS)
	}
	if q.Browser != "" {
		tx = tx.Where("browser = ?", q.Browser)
	}
	if q.Device != "" {
		tx = tx.Where("device = ?", q.Device)
	}
	if q.IP != "" {
		tx = tx.Where("client_ip = ?", q.IP)
	}
	if q.LeakOnly {
		tx = tx.Where("leak_kind <> '' AND leak_kind IS NOT NULL")
	}

	var total int64
	tx.Count(&total)

	var rows []models.AccessLog
	if err := tx.Order("id desc").
		Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).
		Find(&rows).Error; err != nil {
		h.fail(c, 2001, "查询失败")
		return
	}
	h.ok(c, gin.H{
		"items":     rows,
		"total":     total,
		"page":      q.Page,
		"page_size": q.PageSize,
	})
}

// LogFacets GET /api/logs/facets —— 各维度的取值与计数，供前端筛选下拉。
func (h *Handler) LogFacets(c *gin.Context) {
	type kv struct {
		Value string `json:"value"`
		Count int64  `json:"count"`
	}
	group := func(col string) []kv {
		var out []kv
		h.DB.Model(&models.AccessLog{}).
			Select(col + " as value, count(*) as count").
			Where(col + " <> '' AND " + col + " IS NOT NULL").
			Group(col).Order("count desc").Limit(30).Scan(&out)
		return out
	}
	h.ok(c, gin.H{
		"os":      group("os"),
		"browser": group("browser"),
		"device":  group("device"),
		"threat":  group("threat_level"),
	})
}

// LogSummary GET /api/logs/summary —— 顶部概览：总请求、攻击数、泄露数、流量。
func (h *Handler) LogSummary(c *gin.Context) {
	var total, attacks, leaks int64
	var bytes int64
	h.DB.Model(&models.AccessLog{}).Count(&total)
	h.DB.Model(&models.AccessLog{}).Where("threat_level = ?", "攻击").Count(&attacks)
	h.DB.Model(&models.AccessLog{}).Where("leak_kind <> '' AND leak_kind IS NOT NULL").Count(&leaks)
	h.DB.Model(&models.AccessLog{}).Select("COALESCE(SUM(bytes_out),0)").Scan(&bytes)
	h.ok(c, gin.H{
		"total":   total,
		"attacks": attacks,
		"leaks":   leaks,
		"bytes":   bytes,
	})
}
