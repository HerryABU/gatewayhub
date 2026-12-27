package unified

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func testSearchEngine() *Engine {
	p := Profile{Name: "search-test", Sites: []Site{
		{Name: "alpha-shop", Hosts: []string{"shop.example.com"}, Rules: []Rule{
			{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionProxy, Upstream: "shop-pool"},
		}},
		{Name: "beta-api", Hosts: []string{"api.example.com"}, Rules: []Rule{
			{Match: MatchRule{Type: "prefix", Path: "/api/v1"}, Action: ActionProxy, Upstream: "api-pool"},
			{Match: MatchRule{Type: "exact", Path: "/health"}, Action: ActionRespond, Status: 200, Body: "ok"},
		}},
		{Name: "gamma-blog", Hosts: []string{"blog.example.com"}, Rules: []Rule{
			{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionStatic, Root: "/srv/blog"},
		}},
	}, Upstreams: []Upstream{
		{Name: "shop-pool", Servers: []UpstreamServer{{URL: "http://127.0.0.1:9001"}}},
		{Name: "api-pool", Servers: []UpstreamServer{{URL: "http://127.0.0.1:9002"}}},
	}}
	e := NewEngine(nil)
	e.mu.Lock()
	e.reloadLocked(p, "test")
	e.mu.Unlock()
	return e
}

func TestTUISearch(t *testing.T) {
	e := testSearchEngine()
	defer e.Stop()
	keys := []string{"/", "q"}
	idx := 0
	var out bytes.Buffer
	s := &tuiSession{
		e:      e,
		out:    &out,
		readKey: func() (string, error) { if idx >= len(keys) { return "", io.EOF }; k := keys[idx]; idx++; return k, nil },
		readLine: func(prompt string) (string, error) {
			out.WriteString(prompt + "api\r\n")
			return "api", nil
		},
		message: "ready",
	}
	if err := s.loop(); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	pos := strings.Index(text, "搜索「api」(1)")
	if pos < 0 {
		t.Fatalf("search view not rendered: %s", text)
	}
	after := text[pos:]
	if !strings.Contains(after, "搜索「api」命中 1 个站点") {
		t.Fatal("search result message missing")
	}
	if !strings.Contains(after, "beta-api") {
		t.Fatal("matching site missing")
	}
	if strings.Contains(after, "alpha-shop") || strings.Contains(after, "gamma-blog") {
		t.Fatal("non-matching site not filtered out")
	}
}

func TestTUINavigationAndStatus(t *testing.T) {
	e := testSearchEngine()
	defer e.Stop()
	keys := []string{"\x1b[B", "s", "q"}
	idx := 0
	var out bytes.Buffer
	s := &tuiSession{
		e:      e,
		out:    &out,
		readKey: func() (string, error) { if idx >= len(keys) { return "", io.EOF }; k := keys[idx]; idx++; return k, nil },
		readLine: func(prompt string) (string, error) { return "", nil },
		message: "ready",
	}
	if err := s.loop(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "beta-api") || !strings.Contains(out.String(), "状态：") {
		t.Fatal("navigation/status did not render")
	}
}

func TestCUISearch(t *testing.T) {
	e := testSearchEngine()
	defer e.Stop()
	in := strings.NewReader("7\napi\n0\n")
	var out bytes.Buffer
	if err := RunCUI(e, nil, in, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "共命中 1 个站点") || !strings.Contains(text, "beta-api") {
		t.Fatalf("CUI search failed:\n%s", text)
	}
}
