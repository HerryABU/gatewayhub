package handlers

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"gatewayhub/internal/models"
)

// 网站公告板：管理员用 Markdown 撰写，访客在首页阅读。
// 正文以 Markdown 原文存库，渲染与编辑器均由前端 cherry-markdown 承担；
// 服务端只负责权限收敛、字段校验与摘要提取，不输出 HTML。
const (
	maxAnnouncementTitle   = 120 // 标题最大字符数（rune）
	maxAnnouncementSummary = 200 // 手动摘要最大字符数
	maxAnnouncementContent = 100 * 1024
	announcementSummaryLen = 120 // 自动摘要截取长度
)

var (
	mdFenceRe   = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	mdImageRe   = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdInlineRe  = regexp.MustCompile("[*_`~>#]+")
	mdHtmlRe    = regexp.MustCompile(`<[^>]*>`)
	mdSpaceRe   = regexp.MustCompile(`\s+`)
)

type announcementReq struct {
	Title     string `json:"title"`
	Content   string `json:"content"`
	Summary   string `json:"summary"`
	Pinned    bool   `json:"pinned"`
	Published bool   `json:"published"`
}

type announcementPatch struct {
	Pinned    *bool `json:"pinned"`
	Published *bool `json:"published"`
}

func validateAnnouncement(req announcementReq) string {
	title := strings.TrimSpace(req.Title)
	if title == "" || utf8.RuneCountInString(title) > maxAnnouncementTitle {
		return "标题不能为空且不超过 " + strconv.Itoa(maxAnnouncementTitle) + " 字"
	}
	if strings.TrimSpace(req.Content) == "" {
		return "公告内容不能为空"
	}
	if len(req.Content) > maxAnnouncementContent {
		return "公告内容不能超过 100 KB"
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Summary)) > maxAnnouncementSummary {
		return "摘要不超过 " + strconv.Itoa(maxAnnouncementSummary) + " 字"
	}
	return ""
}

// summaryFromMarkdown 生成列表页摘要：剔除代码块/图片/链接/标记符号，取正文前 120 字。
// 仅用于展示，不改变存储的 Markdown 原文。
func summaryFromMarkdown(md, manual string) string {
	if s := strings.TrimSpace(manual); s != "" {
		return s
	}
	s := mdFenceRe.ReplaceAllString(md, " ")
	s = mdImageRe.ReplaceAllString(s, " ")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdHtmlRe.ReplaceAllString(s, " ")
	s = mdInlineRe.ReplaceAllString(s, "")
	s = mdSpaceRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > announcementSummaryLen {
		return string(runes[:announcementSummaryLen]) + "…"
	}
	return s
}

func fillAnnouncementSummary(a *models.Announcement) {
	a.Summary = summaryFromMarkdown(a.Content, a.Summary)
}

// isAdminContext 判断当前请求是否带有效管理员 JWT（由 optionalAuth 注入）。
func isAdminContext(c *gin.Context) bool {
	return c.GetString("username") != ""
}

// ListAnnouncements GET /api/announcements
// 访客只拿到已发布公告，管理员（带有效 JWT）可查看含草稿的全部公告。
func (h *Handler) ListAnnouncements(c *gin.Context) {
	q := h.DB.Model(&models.Announcement{})
	if !isAdminContext(c) {
		q = q.Where("published = ?", true)
	}
	var items []models.Announcement
	if err := q.Order("pinned DESC, created_at DESC, id DESC").Find(&items).Error; err != nil {
		h.fail(c, 2001, "查询公告失败")
		return
	}
	for i := range items {
		fillAnnouncementSummary(&items[i])
	}
	h.ok(c, items)
}

// GetAnnouncement GET /api/announcements/:id
func (h *Handler) GetAnnouncement(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	var a models.Announcement
	if err := h.DB.First(&a, id).Error; err != nil {
		h.fail(c, 1005, "公告不存在")
		return
	}
	if !a.Published && !isAdminContext(c) {
		h.fail(c, 1005, "公告不存在")
		return
	}
	fillAnnouncementSummary(&a)
	h.ok(c, a)
}

// CreateAnnouncement POST /api/announcements（管理员）
func (h *Handler) CreateAnnouncement(c *gin.Context) {
	var req announcementReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	if msg := validateAnnouncement(req); msg != "" {
		h.fail(c, 1002, msg)
		return
	}
	a := models.Announcement{
		Title:     strings.TrimSpace(req.Title),
		Content:   strings.TrimSpace(req.Content),
		Summary:   strings.TrimSpace(req.Summary),
		Pinned:    req.Pinned,
		Published: req.Published,
	}
	if err := h.DB.Create(&a).Error; err != nil {
		h.fail(c, 1004, "保存公告失败")
		return
	}
	fillAnnouncementSummary(&a)
	h.ok(c, a)
}

// UpdateAnnouncement PUT /api/announcements/:id（管理员）
func (h *Handler) UpdateAnnouncement(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	var req announcementReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	if msg := validateAnnouncement(req); msg != "" {
		h.fail(c, 1002, msg)
		return
	}
	var a models.Announcement
	if err := h.DB.First(&a, id).Error; err != nil {
		h.fail(c, 1005, "公告不存在")
		return
	}
	a.Title = strings.TrimSpace(req.Title)
	a.Content = strings.TrimSpace(req.Content)
	a.Summary = strings.TrimSpace(req.Summary)
	a.Pinned = req.Pinned
	a.Published = req.Published
	if err := h.DB.Save(&a).Error; err != nil {
		h.fail(c, 1004, "保存公告失败")
		return
	}
	fillAnnouncementSummary(&a)
	h.ok(c, a)
}

// PatchAnnouncement PATCH /api/announcements/:id（管理员，快捷发布/置顶）
func (h *Handler) PatchAnnouncement(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	var patch announcementPatch
	if err := c.ShouldBindJSON(&patch); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	var a models.Announcement
	if err := h.DB.First(&a, id).Error; err != nil {
		h.fail(c, 1005, "公告不存在")
		return
	}
	if patch.Pinned != nil {
		a.Pinned = *patch.Pinned
	}
	if patch.Published != nil {
		a.Published = *patch.Published
	}
	if err := h.DB.Save(&a).Error; err != nil {
		h.fail(c, 1004, "保存公告失败")
		return
	}
	fillAnnouncementSummary(&a)
	h.ok(c, a)
}

// DeleteAnnouncement DELETE /api/announcements/:id（管理员）
func (h *Handler) DeleteAnnouncement(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	res := h.DB.Delete(&models.Announcement{}, id)
	if res.Error != nil {
		h.fail(c, 1004, "删除公告失败")
		return
	}
	if res.RowsAffected == 0 {
		h.fail(c, 1005, "公告不存在")
		return
	}
	h.okMsg(c, "announcement deleted")
}
