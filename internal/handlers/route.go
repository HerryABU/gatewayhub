package handlers

import (
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gatewayhub/internal/autoconfig"
	"gatewayhub/internal/health"
	"gatewayhub/internal/models"
	"gatewayhub/internal/target"
)

// applyAutoConfig 用探测结果填空缺字段：用户手动填的值永远优先。
// 这样"wxkey 不用填"成立——留空时自动从目标站提取生产 appid 等。
func applyAutoConfig(r *models.Route, enabled bool) {
	if !enabled {
		return
	}
	s := autoconfig.Probe(r.Target)
	if !s.Probed {
		return
	}
	if r.WXAppid == "" {
		r.WXAppid = s.WXAppid
	}
	if r.OAuthRedirectMap == "" {
		r.OAuthRedirectMap = s.OAuthRedirectMap
	}
	if !r.SDKOriginAuth && s.SDKOriginAuth {
		r.SDKOriginAuth = true
	}
	if !r.TLSSkipVerify && s.TLSSkipVerify {
		r.TLSSkipVerify = true
	}
	if r.ResponseStrip == "" {
		r.ResponseStrip = s.ResponseStrip
	}
	if r.SessionBridge == "" {
		r.SessionBridge = s.SessionBridge
	}
	if r.IframeBridge == "" {
		r.IframeBridge = s.IframeBridge
	}
	if r.CookieHat == "" {
		r.CookieHat = s.CookieHat
	}
	if !r.DropForeign && s.DropForeign {
		r.DropForeign = true
	}
}

var prefixRe = regexp.MustCompile(`^[a-z][a-z0-9\-]*(\/[a-z][a-z0-9\-]*)*$`)

var reservedPrefixes = map[string]bool{
	"api":     true,
	"assets":  true,
	"static":  true,
	"favicon": true,
}

type routeReq struct {
	Name             string `json:"name"`
	Target           string `json:"target"`
	Description      string `json:"description"`
	Timeout          int    `json:"timeout"`
	Interval         int    `json:"interval"`
	Status           string `json:"status"`
	CookieHat        string `json:"cookie_hat"`
	DropForeign      bool   `json:"drop_foreign_cookies"`
	TLSSkipVerify    bool   `json:"tls_insecure_skip_verify"`
	SDKOriginAuth    bool   `json:"sdk_origin_auth"`
	WXAppid          string `json:"wx_appid"`
	OAuthRedirectMap string `json:"oauth_redirect_map"`
	Passthrough      bool   `json:"passthrough"`
	ResponseStrip    string `json:"response_strip"`
	IframeBridge     string `json:"iframe_bridge"`
	SessionBridge    string `json:"session_bridge"`
	UpstreamProxy    string `json:"upstream_proxy"`
	AutoConfig       *bool  `json:"auto_config"` // nil/true=自动探测；false=纯手动
}

// validatePrefix 校验转发名（支持多级前缀，如 "v2/beta"，每段以小写字母开头）
func validatePrefix(prefix string) (string, bool) {
	prefix = strings.TrimSpace(prefix)
	if len(prefix) < 3 || len(prefix) > 60 {
		return "", false
	}
	if !prefixRe.MatchString(prefix) {
		return "", false
	}
	first := prefix
	if i := strings.Index(prefix, "/"); i >= 0 {
		first = prefix[:i]
	}
	if reservedPrefixes[first] {
		return "", false
	}
	return prefix, true
}

// ListRoutes GET /api/routes（公开，合并健康状态 + 延迟 + 分段历史）
// publicRoutes 把路由列表收敛成访客视角：只保留 active、清空 target（后端地址）。
// 用于 GET /api/routes 对未登录访客返回——避免停用服务与后端拓扑从接口泄漏。
func publicRoutes(routes []models.Route) []models.Route {
	out := make([]models.Route, 0, len(routes))
	for _, r := range routes {
		if r.Status != models.StatusActive {
			continue
		}
		r.Target = ""
		out = append(out, r)
	}
	return out
}

func (h *Handler) ListRoutes(c *gin.Context) {
	var routes []models.Route
	if err := h.DB.Order("id asc").Find(&routes).Error; err != nil {
		h.fail(c, 2001, "查询失败")
		return
	}
	// 访客视角：只返回已启用路由，且隐藏后端地址（target）——
	// 该接口供访客主页展示服务列表，未启用路由与后端拓扑属管理信息。
	if c.GetString("username") == "" {
		routes = publicRoutes(routes)
	}
	infoMap := h.Health.InfoMap()
	historyMap := h.Health.HistoryMap()
	type item struct {
		models.Route
		Health    string                `json:"health"`
		LatencyMs int64                 `json:"latency_ms"`
		CertDays  int                   `json:"cert_days"`
		History   []health.HistoryPoint `json:"history"`
	}
	list := make([]item, 0, len(routes))
	for _, r := range routes {
		info, ok := infoMap[r.Prefix]
		if !ok {
			info = health.Info{Status: models.HealthUnknown}
		}
		hist := historyMap[r.Prefix]
		if hist == nil {
			hist = []health.HistoryPoint{}
		}
		list = append(list, item{
			Route:     r,
			Health:    info.Status,
			LatencyMs: info.LatencyMs,
			CertDays:  info.CertDays,
			History:   hist,
		})
	}
	h.ok(c, list)
}

// CreateRoute POST /api/routes
func (h *Handler) CreateRoute(c *gin.Context) {
	var req struct {
		Name             string `json:"name" binding:"required"`
		Prefix           string `json:"prefix" binding:"required"`
		Target           string `json:"target" binding:"required"`
		Description      string `json:"description"`
		Timeout          int    `json:"timeout"`
		Interval         int    `json:"interval"`
		Status           string `json:"status"`
		CookieHat        string `json:"cookie_hat"`
		DropForeign      bool   `json:"drop_foreign_cookies"`
		TLSSkipVerify    bool   `json:"tls_insecure_skip_verify"`
		SDKOriginAuth    bool   `json:"sdk_origin_auth"`
		WXAppid          string `json:"wx_appid"`
		OAuthRedirectMap string `json:"oauth_redirect_map"`
		Passthrough      bool   `json:"passthrough"`
		ResponseStrip    string `json:"response_strip"`
		IframeBridge     string `json:"iframe_bridge"`
		SessionBridge    string `json:"session_bridge"`
		UpstreamProxy    string `json:"upstream_proxy"`
		AutoConfig       *bool  `json:"auto_config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 2 || len(name) > 30 {
		h.fail(c, 1001, "服务名称长度须为 2-30 字符")
		return
	}
	prefix, ok := validatePrefix(req.Prefix)
	if !ok {
		h.fail(c, 1001, "转发名须为 3-60 字符，以小写字母开头，每段仅含小写字母/数字/连字符（可用 / 分隔多级，如 v2/beta），且不可为保留名")
		return
	}
	if _, err := target.Parse(req.Target); err != nil {
		h.fail(c, 1001, "后端地址格式错误，支持 :8080、:8080/api/v1、完整 URL 或含 ${ENV} 环境变量；"+err.Error())
		return
	}
	timeout := req.Timeout
	if timeout == 0 {
		timeout = 5
	}
	if timeout < 1 || timeout > 60 {
		h.fail(c, 1001, "超时时间须在 1-60 秒之间")
		return
	}
	interval := req.Interval
	if interval == 0 {
		interval = 30
	}
	if interval < 5 || interval > 86400 {
		h.fail(c, 1001, "检查间隔须在 5-86400 秒之间")
		return
	}
	status := req.Status
	if status == "" {
		status = models.StatusActive
	}
	if status != models.StatusActive && status != models.StatusInactive {
		h.fail(c, 1001, "状态非法")
		return
	}

	var count int64
	h.DB.Model(&models.Route{}).Where("prefix = ?", prefix).Count(&count)
	if count > 0 {
		h.fail(c, 1003, "转发名 '"+prefix+"' 已存在")
		return
	}

	route := models.Route{
		Name:             name,
		Prefix:           prefix,
		Target:           strings.TrimSpace(req.Target),
		Description:      strings.TrimSpace(req.Description),
		Timeout:          timeout,
		Interval:         interval,
		Status:           status,
		CookieHat:        strings.TrimSpace(req.CookieHat),
		DropForeign:      req.DropForeign,
		TLSSkipVerify:    req.TLSSkipVerify,
		SDKOriginAuth:    req.SDKOriginAuth,
		WXAppid:          strings.TrimSpace(req.WXAppid),
		OAuthRedirectMap: strings.TrimSpace(req.OAuthRedirectMap),
		Passthrough:      req.Passthrough,
		ResponseStrip:    strings.TrimSpace(req.ResponseStrip),
		IframeBridge:     strings.TrimSpace(req.IframeBridge),
		SessionBridge:    strings.TrimSpace(req.SessionBridge),
		UpstreamProxy:    strings.TrimSpace(req.UpstreamProxy),
		AutoConfig:       req.AutoConfig == nil || *req.AutoConfig,
	}
	// 自动探测：填空缺字段（wxappid/oauth 映射/WAF 头/cookie 帽子等），
	// 手动填过的值优先。探测失败不阻塞创建。
	applyAutoConfig(&route, route.AutoConfig)
	if err := h.DB.Create(&route).Error; err != nil {
		h.fail(c, 2001, "创建失败")
		return
	}
	// 热加载到内存路由表
	if err := h.Proxy.Upsert(route); err != nil {
		h.fail(c, 2001, "路由热加载失败")
		return
	}
	h.ok(c, route)
}

// UpdateRoute PUT /api/routes/:prefix（转发名不可修改）
func (h *Handler) UpdateRoute(c *gin.Context) {
	prefix := c.Param("prefix")
	var route models.Route
	if err := h.DB.Where("prefix = ?", prefix).First(&route).Error; err != nil {
		h.fail(c, 1002, "路由不存在")
		return
	}
	var req routeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) < 2 || len(name) > 30 {
		h.fail(c, 1001, "服务名称长度须为 2-30 字符")
		return
	}
	if _, err := target.Parse(req.Target); err != nil {
		h.fail(c, 1001, "后端地址格式错误，支持 :8080、:8080/api/v1、完整 URL 或含 ${ENV} 环境变量；"+err.Error())
		return
	}
	timeout := req.Timeout
	if timeout == 0 {
		timeout = route.Timeout
	}
	if timeout < 1 || timeout > 60 {
		h.fail(c, 1001, "超时时间须在 1-60 秒之间")
		return
	}
	interval := req.Interval
	if interval == 0 {
		interval = route.Interval
	}
	if interval < 5 || interval > 86400 {
		h.fail(c, 1001, "检查间隔须在 5-86400 秒之间")
		return
	}
	status := req.Status
	if status == "" {
		status = route.Status
	}
	if status != models.StatusActive && status != models.StatusInactive {
		h.fail(c, 1001, "状态非法")
		return
	}

	route.Name = name
	route.Target = strings.TrimSpace(req.Target)
	route.Description = strings.TrimSpace(req.Description)
	route.Timeout = timeout
	route.Interval = interval
	route.Status = status
	route.CookieHat = strings.TrimSpace(req.CookieHat)
	route.DropForeign = req.DropForeign
	route.TLSSkipVerify = req.TLSSkipVerify
	route.SDKOriginAuth = req.SDKOriginAuth
	route.WXAppid = strings.TrimSpace(req.WXAppid)
	route.OAuthRedirectMap = strings.TrimSpace(req.OAuthRedirectMap)
	route.Passthrough = req.Passthrough
	route.ResponseStrip = strings.TrimSpace(req.ResponseStrip)
	route.IframeBridge = strings.TrimSpace(req.IframeBridge)
	route.SessionBridge = strings.TrimSpace(req.SessionBridge)
	route.UpstreamProxy = strings.TrimSpace(req.UpstreamProxy)
	if req.AutoConfig != nil {
		route.AutoConfig = *req.AutoConfig
	}
	// 目标站变了或字段仍空时重探；手动值优先。
	applyAutoConfig(&route, route.AutoConfig)
	if err := h.DB.Save(&route).Error; err != nil {
		h.fail(c, 2001, "更新失败")
		return
	}
	if err := h.Proxy.Upsert(route); err != nil {
		h.fail(c, 2001, "路由热加载失败")
		return
	}
	h.okMsg(c, "route updated")
}

// DeleteRoute DELETE /api/routes/:prefix
func (h *Handler) DeleteRoute(c *gin.Context) {
	prefix := c.Param("prefix")
	var route models.Route
	if err := h.DB.Where("prefix = ?", prefix).First(&route).Error; err != nil {
		h.fail(c, 1002, "路由不存在")
		return
	}
	if err := h.DB.Delete(&route).Error; err != nil {
		h.fail(c, 2001, "删除失败")
		return
	}
	h.Proxy.Remove(prefix)
	h.okMsg(c, "route deleted")
}

// UpdateRouteStatus PATCH /api/routes/:prefix/status
func (h *Handler) UpdateRouteStatus(c *gin.Context) {
	prefix := c.Param("prefix")
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	if req.Status != models.StatusActive && req.Status != models.StatusInactive {
		h.fail(c, 1001, "状态非法")
		return
	}
	var route models.Route
	if err := h.DB.Where("prefix = ?", prefix).First(&route).Error; err != nil {
		h.fail(c, 1002, "路由不存在")
		return
	}
	route.Status = req.Status
	if err := h.DB.Save(&route).Error; err != nil {
		h.fail(c, 2001, "更新失败")
		return
	}
	if err := h.Proxy.Upsert(route); err != nil {
		h.fail(c, 2001, "路由热加载失败")
		return
	}
	h.okMsg(c, "status updated")
}

var _ = gorm.ErrRecordNotFound
