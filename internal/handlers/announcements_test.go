package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gatewayhub/internal/models"
	"github.com/glebarez/sqlite"
)

func TestValidateAnnouncement(t *testing.T) {
	cases := []struct {
		name string
		req  announcementReq
		bad  bool
	}{
		{"valid", announcementReq{Title: "系统升级通知", Content: "# 标题\n\n正文内容"}, false},
		{"empty title", announcementReq{Title: "  ", Content: "正文"}, true},
		{"long title", announcementReq{Title: strings.Repeat("字", 121), Content: "正文"}, true},
		{"empty content", announcementReq{Title: "标题", Content: " \n "}, true},
		{"too big", announcementReq{Title: "标题", Content: strings.Repeat("a", maxAnnouncementContent+1)}, true},
		{"long summary", announcementReq{Title: "标题", Content: "正文", Summary: strings.Repeat("字", 201)}, true},
	}
	for _, c := range cases {
		got := validateAnnouncement(c.req)
		if (got != "") != c.bad {
			t.Errorf("%s: validate=%q bad=%v", c.name, got, c.bad)
		}
	}
}

func TestSummaryFromMarkdown(t *testing.T) {
	md := "## 维护公告\n\n```go\nfmt.Println(\"ignore me\")\n```\n\n请于 **[今晚 22:00](https://example.com)** 前保存工作，![图](/a.png) 谢谢！"
	got := summaryFromMarkdown(md, "")
	if strings.Contains(got, "fmt.Println") || strings.Contains(got, "https://") || strings.Contains(got, "![图]") {
		t.Fatalf("摘要未清理代码块/链接/图片: %q", got)
	}
	if !strings.Contains(got, "维护公告") || !strings.Contains(got, "今晚 22:00") {
		t.Fatalf("摘要丢失正文: %q", got)
	}
	if got := summaryFromMarkdown(md, "手动摘要"); got != "手动摘要" {
		t.Fatalf("手动摘要未优先: %q", got)
	}
}

func newAnnouncementTestHandler(t *testing.T) (*Handler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:announcements_handler_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Announcement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Exec("DELETE FROM announcements")
	return &Handler{DB: db}, db
}

func TestListAnnouncementsVisibilityAndOrder(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, db := newAnnouncementTestHandler(t)
	items := []models.Announcement{
		{Title: "普通已发布", Content: "正文 A", Published: true},
		{Title: "置顶已发布", Content: "正文 B", Published: true, Pinned: true},
		{Title: "草稿", Content: "正文 C", Published: false},
	}
	if err := db.Create(&items).Error; err != nil {
		t.Fatal(err)
	}

	call := func(admin bool) []models.Announcement {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		if admin {
			c.Set("username", "admin")
		}
		h.ListAnnouncements(c)
		var resp struct {
			Code int                    `json:"code"`
			Data []models.Announcement `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Code != 0 {
			t.Fatalf("code=%d body=%s", resp.Code, w.Body.String())
		}
		return resp.Data
	}

	visitor := call(false)
	if len(visitor) != 2 || visitor[0].Title != "置顶已发布" {
		t.Fatalf("访客应只见 2 条且置顶优先: %+v", visitor)
	}
	admin := call(true)
	if len(admin) != 3 {
		t.Fatalf("管理员应见全部 3 条（含草稿）: %+v", admin)
	}
}

func TestGetAnnouncementDraftHiddenFromVisitor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, db := newAnnouncementTestHandler(t)
	a := models.Announcement{Title: "草稿", Content: "内部内容", Published: false}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(uint64(a.ID), 10)}}
	h.GetAnnouncement(c)
	var resp struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Code == 0 {
		t.Fatalf("访客不应读到草稿: %s", w.Body.String())
	}
}
