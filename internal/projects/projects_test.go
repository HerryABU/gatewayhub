package projects

import (
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"gatewayhub/internal/models"
	"gatewayhub/internal/proxy"
	"gatewayhub/internal/stats"
	"gatewayhub/internal/unified"
)

func TestValidate(t *testing.T) {
	p := emptyTest("shop", ModePath, "shop", "http://127.0.0.1:9001")
	if errs := Validate(p); len(errs) > 0 {
		t.Fatalf("valid path project rejected: %v", errs)
	}
	p.Mode = ModeClassic
	p.Domains = []string{"shop.example.com"}
	p.Options.RateLimit = "10r/s"
	if errs := Validate(p); len(errs) > 0 {
		t.Fatalf("valid classic project rejected: %v", errs)
	}
	p.Options.RateLimit = "bad"
	p.Backends = []Backend{{URL: "not-a-url"}}
	if errs := Validate(p); len(errs) < 2 {
		t.Fatalf("expected validation errors, got %v", errs)
	}
}

func emptyTest(name, mode, prefix, backend string) Project {
	return Project{
		Name: name, Mode: mode, Enabled: true, Prefix: prefix,
		MatchType: "prefix", PathPattern: "/",
		Backends: []Backend{{URL: backend, Weight: 1}},
		Strategy: "round_robin",
	}
}

func TestCompilePath(t *testing.T) {
	p := emptyTest("订单服务", ModePath, "java-order", "http://127.0.0.1:8080")
	p.ID = 7
	p.Options.Timeout = 12
	p.Options.CookieHat = "gh_order"
	p.Options.BackendPath = "/api/v1"
	route, err := CompilePath(p)
	if err != nil {
		t.Fatal(err)
	}
	if route.Prefix != "java-order" || route.Target != "http://127.0.0.1:8080/api/v1" || route.CookieHat != "gh_order" || route.ProjectID != 7 {
		t.Fatalf("unexpected route: %+v", route)
	}
	if route.Status != models.StatusActive || !route.AutoConfig {
		t.Fatalf("unexpected defaults: %+v", route)
	}
}

func TestCompileClassic(t *testing.T) {
	p := emptyTest("经典 API", ModeClassic, "", "http://127.0.0.1:9001")
	p.ID = 3
	p.Domains = []string{"api.example.com"}
	p.Backends = append(p.Backends, Backend{URL: "http://127.0.0.1:9002", Weight: 2, Backup: true})
	p.Strategy = "least_conn"
	p.Options.RateLimit = "10r/s"
	p.Options.BasicAuthUsers = "admin:secret"
	p.Options.ResponseHeaders = map[string]string{"X-Gateway": "GatewayHub"}
	p.Options.Gzip = true
	p.Options.HealthCheckPath = "/health"
	prof := CompileClassic([]Project{p})
	if len(prof.Sites) != 1 || len(prof.Upstreams) != 1 || len(prof.Middlewares) != 2 {
		t.Fatalf("sites=%d upstreams=%d mws=%d", len(prof.Sites), len(prof.Upstreams), len(prof.Middlewares))
	}
	if !prof.Globals.Gzip || prof.Sites[0].Hosts[0] != "api.example.com" {
		t.Fatalf("unexpected profile: %+v", prof)
	}
	if prof.Upstreams[0].Strategy != "least_conn" || prof.Upstreams[0].HealthCheck == nil {
		t.Fatalf("unexpected upstream: %+v", prof.Upstreams[0])
	}
	if prof.Sites[0].Rules[0].Headers.Response["X-Gateway"] != "GatewayHub" {
		t.Fatal("response header lost")
	}
	if errs := prof.Validate(); len(errs) > 0 {
		t.Fatalf("compiled profile invalid: %v", errs)
	}
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	dsn := fmt.Sprintf("file:projects_%d_test?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Route{}, &models.Project{}, &models.UnifiedProfile{}); err != nil {
		t.Fatal(err)
	}
	proxyMgr := proxy.NewManager(db, stats.NewWriter(db, nil, 1, 1, time.Second, 1), "", proxy.SelfInfo{Port: 8088})
	uni := unified.NewEngine(db)
	t.Cleanup(func() { uni.Stop() })
	return NewService(db, proxyMgr, uni)
}

func TestServiceReconcile(t *testing.T) {
	svc := newTestService(t)
	// 1. 路径式项目 → 原生路由
	p := emptyTest("路径站", ModePath, "path-demo", "http://127.0.0.1:9001")
	saved, err := svc.Save(p)
	if err != nil {
		t.Fatal(err)
	}
	var routes []models.Route
	if err := svc.db.Find(&routes).Error; err != nil {
		t.Fatal(err)
	}
	if len(routes) != 1 || routes[0].Prefix != "path-demo" || routes[0].ProjectID != saved.ID {
		t.Fatalf("path route not synced: %+v", routes)
	}
	if _, ok := svc.proxy.Get("path-demo"); !ok {
		t.Fatal("path route not hot-loaded into proxy manager")
	}

	// 2. 切到经典式 → 旧路径路由清理，生成统一站点
	saved.Mode = ModeClassic
	saved.Domains = []string{"classic.example.com"}
	saved.Prefix = ""
	if _, err := svc.Save(*saved); err != nil {
		t.Fatal(err)
	}
	routes = nil
	_ = svc.db.Find(&routes).Error
	if len(routes) != 0 {
		t.Fatalf("old path route not removed: %+v", routes)
	}
	if _, ok := svc.proxy.Get("path-demo"); ok {
		t.Fatal("old path route still in proxy manager")
	}
	prof := svc.uni.Profile()
	if len(prof.Sites) != 1 || prof.Sites[0].Hosts[0] != "classic.example.com" {
		t.Fatalf("classic site not applied: %+v", prof.Sites)
	}

	// 3. 删除项目 → 统一配置停用
	if err := svc.Delete(saved.ID); err != nil {
		t.Fatal(err)
	}
	if svc.uni.Enabled() {
		t.Fatal("unified engine still enabled after deleting last classic project")
	}
}
