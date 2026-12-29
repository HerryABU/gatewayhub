package unified

import (
	"compress/gzip"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleNginx = `
http {
  upstream app_pool {
    least_conn;
    server 127.0.0.1:9001 weight=3 max_fails=2 fail_timeout=5s;
    server 127.0.0.1:9002 backup;
    keepalive 32;
  }
  limit_req_zone $binary_remote_addr zone=api:10m rate=10r/s;
  gzip on;
  client_max_body_size 10m;
  server {
    listen 8080;
    server_name app.example.com www.example.com;
    ssl_certificate /etc/ssl/app.crt;
    ssl_certificate_key /etc/ssl/app.key;
    location /api/ {
      limit_req zone=api burst=20 nodelay;
      proxy_pass http://app_pool;
      proxy_set_header X-Real-IP $remote_addr;
      add_header X-Gateway GatewayHub always;
      proxy_read_timeout 15s;
    }
    location = /health { return 200 "ok"; }
    location /old/ { return 301 https://$host/new/; }
    location / {
      root /var/www/app;
      try_files $uri $uri/ /index.html;
    }
    deny 192.168.1.0/24;
  }
}
`

func TestParseNginx(t *testing.T) {
	res, err := Parse(sampleNginx, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Detected != "nginx" {
		t.Fatalf("detected=%s want nginx", res.Report.Detected)
	}
	if len(res.Profile.Sites) != 1 || len(res.Profile.Upstreams) != 1 {
		t.Fatalf("sites=%d upstreams=%d", len(res.Profile.Sites), len(res.Profile.Upstreams))
	}
	u := res.Profile.Upstreams[0]
	if u.Name != "app_pool" || u.Strategy != "least_conn" || len(u.Servers) != 2 {
		t.Fatalf("unexpected upstream: %+v", u)
	}
	if !u.Servers[1].Backup || u.Servers[0].Weight != 3 {
		t.Fatalf("unexpected servers: %+v", u.Servers)
	}
	site := res.Profile.Sites[0]
	if len(site.Hosts) != 2 || site.TLS == nil || site.TLS.CertFile != "/etc/ssl/app.crt" {
		t.Fatalf("unexpected site: %+v", site)
	}
	if !res.Profile.Globals.Gzip {
		t.Fatal("gzip not translated")
	}
	if len(site.Rules) != 4 {
		t.Fatalf("rules=%d want 4", len(site.Rules))
	}
	foundAPI, foundRedirect, foundStatic := false, false, false
	for _, r := range site.Rules {
		switch {
		case r.Match.Path == "/api/" && r.Action == ActionProxy:
			foundAPI = true
			if r.Upstream != "app_pool" || r.Headers == nil || r.Headers.Request["X-Real-IP"] == "" {
				t.Fatalf("api rule incomplete: %+v", r)
			}
		case r.Match.Path == "/old/" && r.Action == ActionRedirect:
			foundRedirect = true
			if r.Redirect.Code != 301 {
				t.Fatalf("redirect code=%d", r.Redirect.Code)
			}
		case r.Match.Path == "/" && r.Action == ActionStatic:
			foundStatic = true
			if len(r.TryFiles) != 3 {
				t.Fatalf("try_files=%v", r.TryFiles)
			}
		}
	}
	if !foundAPI || !foundRedirect || !foundStatic {
		t.Fatalf("missing rules: api=%v redirect=%v static=%v", foundAPI, foundRedirect, foundStatic)
	}
	if errs := res.Profile.Validate(); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
}

const sampleCaddy = `example.com:8080 {
  root * /srv/www
  encode gzip
  handle_path /api/* {
    reverse_proxy 127.0.0.1:9001 127.0.0.1:9002 {
      lb_policy least_conn
      health_uri /health
    }
    header_up X-From-Gateway caddy
  }
  redir /old /new 301
  respond /ping 200 "pong"
  request_body {
    max_size 10MB
  }
}`

func TestParseCaddyfile(t *testing.T) {
	res, err := Parse(sampleCaddy, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.Detected != "caddy" {
		t.Fatalf("detected=%s want caddy", res.Report.Detected)
	}
	if len(res.Profile.Sites) != 1 || len(res.Profile.Upstreams) != 1 {
		t.Fatalf("sites=%d upstreams=%d", len(res.Profile.Sites), len(res.Profile.Upstreams))
	}
	u := res.Profile.Upstreams[0]
	if len(u.Servers) != 2 || u.Strategy != "least_conn" || u.HealthCheck == nil || u.HealthCheck.Path != "/health" {
		t.Fatalf("unexpected caddy upstream: %+v", u)
	}
	if !res.Profile.Globals.Gzip {
		t.Fatal("encode gzip not translated")
	}
	if errs := res.Profile.Validate(); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
}

const sampleTraefik = `
entryPoints:
  web:
    address: ":8080"
http:
  routers:
    app-api:
      entryPoints: [web]
      rule: "Host('app.example.com') && PathPrefix('/api')"
      middlewares: [api-rate]
      service: app-pool
  services:
    app-pool:
      loadBalancer:
        servers:
          - url: "http://127.0.0.1:9001"
            weight: 3
        healthCheck:
          path: /health
          interval: 10s
  middlewares:
    api-rate:
      rateLimit:
        average: 10
        burst: 20
`

const sampleTraefikLabels = `
traefik.http.routers.web.rule=Host('web.example.com') && PathPrefix('/app')
traefik.http.routers.web.service=web-svc
traefik.http.routers.web.entrypoints=web
traefik.http.services.web-svc.loadbalancer.server.url=http://127.0.0.1:7000
traefik.http.middlewares.strip.stripPrefix.prefixes=/app
traefik.http.middlewares.auth.basicAuth.users=admin:secret
`

func TestParseTraefik(t *testing.T) {
	for name, src := range map[string]string{"yaml": sampleTraefik, "labels": sampleTraefikLabels} {
		t.Run(name, func(t *testing.T) {
			res, err := Parse(src, "auto")
			if err != nil {
				t.Fatal(err)
			}
			if res.Report.Detected != "traefik" {
				t.Fatalf("detected=%s want traefik", res.Report.Detected)
			}
			if len(res.Profile.Sites) == 0 || len(res.Profile.Upstreams) == 0 {
				t.Fatalf("sites=%d upstreams=%d", len(res.Profile.Sites), len(res.Profile.Upstreams))
			}
			if errs := res.Profile.Validate(); len(errs) > 0 {
				t.Fatalf("validate: %v", errs)
			}
		})
	}
	res, _ := Parse(sampleTraefik, "traefik")
	if len(res.Profile.Middlewares) != 1 || res.Profile.Middlewares[0].Type != "rate_limit" {
		t.Fatalf("middlewares=%+v", res.Profile.Middlewares)
	}
	if res.Profile.Upstreams[0].HealthCheck == nil {
		t.Fatal("healthcheck lost")
	}
}

func TestExportFormats(t *testing.T) {
	res, err := Parse(sampleNginx, "nginx")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"nginx", "caddy", "traefik", "simple", "json"} {
		out, err := Export(res.Profile, format)
		if err != nil || strings.TrimSpace(out) == "" {
			t.Fatalf("export %s failed: err=%v out=%q", format, err, out)
		}
	}
	// 反向导出后应能再次解析
	caddyOut, _ := Export(res.Profile, "caddy")
	re, err := Parse(caddyOut, "caddy")
	if err != nil || len(re.Profile.Sites) == 0 {
		t.Fatalf("caddy re-parse failed: %v", err)
	}
}

func buildTestEngine(t *testing.T, p Profile, handler http.Handler) (*Engine, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	u := srv.URL
	for ui := range p.Upstreams {
		for i := range p.Upstreams[ui].Servers {
			p.Upstreams[ui].Servers[i].URL = u
		}
	}
	for i := range p.Sites {
		for j := range p.Sites[i].Rules {
			if p.Sites[i].Rules[j].Target != "" {
				p.Sites[i].Rules[j].Target = u
			}
		}
	}
	e := NewEngine(nil)
	e.mu.Lock()
	e.reloadLocked(p, "test")
	e.mu.Unlock()
	t.Cleanup(func() { srv.Close(); e.Stop() })
	return e, srv
}

func TestRuntimeProxyRewriteHeadersGzip(t *testing.T) {
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Backend", "hit")
		w.Header().Set("X-Remove-Me", "secret")
		_, _ = io.WriteString(w, "PATH="+r.URL.Path+" XREAL="+r.Header.Get("X-Real-IP")+" STRIPPED="+r.Header.Get("X-Drop"))
	})
	p := Profile{
		Sites: []Site{{Name: "test", Rules: []Rule{{
			Match:  MatchRule{Type: "prefix", Path: "/api"},
			Action: ActionProxy,
			Target: "http://127.0.0.1:1",
			Rewrite: &PathRewrite{StripPrefix: "/api", Prefix: "/v2"},
			Headers: &HeaderOps{
				Request:        map[string]string{"X-Real-IP": "1.2.3.4"},
				RequestRemove:  []string{"X-Drop"},
				Response:       map[string]string{"X-Gateway": "GatewayHub"},
				ResponseRemove: []string{"X-Remove-Me"},
			},
		}}}},
		Globals: GlobalOptions{Gzip: true},
	}
	e, _ := buildTestEngine(t, p, backend)
	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/api/users", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("X-Drop", "should-be-removed")
	rec := httptest.NewRecorder()
	if !e.Match(req) {
		t.Fatal("engine did not match")
	}
	e.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip, got %v", rec.Header())
	}
	gz, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(gz)
	_ = gz.Close()
	if !strings.Contains(string(body), "PATH=/v2/users") || !strings.Contains(string(body), "XREAL=1.2.3.4") || strings.Contains(string(body), "STRIPPED=should-be-removed") {
		t.Fatalf("unexpected body: %s", body)
	}
	if rec.Header().Get("X-Gateway") != "GatewayHub" || rec.Header().Get("X-Remove-Me") != "" {
		t.Fatalf("response header ops failed: %v", rec.Header())
	}
}

func TestRuntimeMiddlewares(t *testing.T) {
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok:"+r.Header.Get("X-Auth"))
	})
	p := Profile{
		Middlewares: []Middleware{
			{Name: "auth", Type: "basic_auth", Users: map[string]string{"admin": "secret"}, Realm: "Test"},
			{Name: "limit", Type: "rate_limit", Rate: "1r/s", Burst: 1, Key: "ip"},
			{Name: "acl", Type: "ip_deny", CIDRs: []string{"10.9.9.9/32"}},
			{Name: "maxbody", Type: "body_limit", MaxBody: "16b"},
		},
		Sites: []Site{{Name: "sec", Hosts: []string{"sec.example.com"}, Middlewares: []string{"auth", "limit", "acl", "maxbody"},
			Rules: []Rule{{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionProxy, Target: "http://127.0.0.1:1"}}}},
	}
	e, _ := buildTestEngine(t, p, backend)
	call := func(auth string, remote string, body string) int {
		req := httptest.NewRequest(http.MethodPost, "http://sec.example.com/", strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(auth)))
		}
		req.RemoteAddr = remote + ":12345"
		
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := call("", "1.1.1.1", ""); code != 401 {
		t.Fatalf("want 401 got %d", code)
	}
	if code := call("admin:secret", "10.9.9.9", ""); code != 403 {
		t.Fatalf("want 403 (deny) got %d", code)
	}
	if code := call("admin:secret", "1.1.1.1", strings.Repeat("x", 100)); code != 413 {
		t.Fatalf("want 413 got %d", code)
	}
	if code := call("admin:secret", "1.1.1.1", ""); code != 200 {
		t.Fatalf("want 200 got %d", code)
	}
	if code := call("admin:secret", "1.1.1.1", ""); code != 429 {
		t.Fatalf("want 429 got %d", code)
	}
}

func TestRuntimeStaticRedirectAndCatchAll(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>SPA</h1>"), 0o644)
	p := Profile{
		Sites: []Site{
			{Name: "catch-all", Rules: []Rule{
				{Match: MatchRule{Type: "exact", Path: "/go"}, Action: ActionRedirect, Redirect: &Redirect{URL: "https://example.org", Code: 301}, Status: 301},
				{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionStatic, Root: dir, TryFiles: []string{"$uri", "$uri/", "/index.html"}},
			}},
		},
	}
	e := NewEngine(nil)
	e.mu.Lock()
	e.reloadLocked(p, "test")
	e.mu.Unlock()
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/go", nil))
	if rec.Code != 301 || rec.Header().Get("Location") != "https://example.org" {
		t.Fatalf("redirect failed: code=%d loc=%s", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/anything/deep", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "SPA") {
		t.Fatalf("static fallback failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	// 反向代理独立端口：catch-all 站点应完整接管该端口（含 /api/ 等业务前缀）
	if !e.Match(httptest.NewRequest(http.MethodGet, "http://localhost/api/routes", nil)) {
		t.Fatal("catch-all should own the dedicated reverse-proxy port")
	}
}

func TestRuntimeWeightedLoadBalancing(t *testing.T) {
	counts := map[string]int{}
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 通过不同 Host 区分命中节点（测试环境两节点指向同一测试服务，仅验证调度分散）
		_, _ = io.WriteString(w, r.Header.Get("X-Selected"))
	})
	_ = backend
	p := Profile{
		Upstreams: []Upstream{{Name: "pool", Strategy: "round_robin", Servers: []UpstreamServer{
			{URL: "http://127.0.0.1:9001", Weight: 1},
			{URL: "http://127.0.0.1:9002", Weight: 1},
		}}},
		Sites: []Site{{Name: "lb", Rules: []Rule{{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionProxy, Upstream: "pool"}}}},
	}
	cp := compileProfile(p)
	cu := cp.upstreams["pool"]
	tr := &upstreamTransport{engine: NewEngine(nil), up: cu}
	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://lb/", nil)
		srv := tr.pick(req)
		counts[srv.URL]++
	}
	if counts["http://127.0.0.1:9001"] != 10 || counts["http://127.0.0.1:9002"] != 10 {
		t.Fatalf("unbalanced: %+v", counts)
	}
}
