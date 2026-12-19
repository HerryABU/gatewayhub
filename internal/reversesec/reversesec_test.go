package reversesec

import (
	"net/http"
	"strings"
	"testing"
)

func TestCleanQuery(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"normal", "a=1&b=2", "a=1&b=2"},
		{"encoded", "a=%E4%B8%AD&b=x+y", "a=%E4%B8%AD&b=x+y"},
		{"bad escape", "a=1&b=%zz", ""},
		{"semicolon rejected", "a=1;b=2", ""}, // ParseQuery 视分号为非法分隔符，整串丢弃更安全
	}
	for _, c := range cases {
		if got := CleanQuery(c.raw); got != c.want {
			t.Errorf("%s: CleanQuery(%q)=%q want %q", c.name, c.raw, got, c.want)
		}
	}
}

func TestCleanQueryOverLimit(t *testing.T) {
	// 超过 10000 个参数时 ParseQuery 会失败，必须整体丢弃，
	// 不能让「Rewrite 看不见」的尾随参数被转发。
	var b strings.Builder
	for i := 0; i < MaxQueryParams+2; i++ {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString("a=")
	}
	b.WriteString("&hidden=y")
	if got := CleanQuery(b.String()); got != "" {
		t.Errorf("over-limit query must be dropped, got %q", got)
	}
}

func TestQueryParamCount(t *testing.T) {
	if got := QueryParamCount(""); got != 0 {
		t.Errorf("empty count=%d", got)
	}
	if got := QueryParamCount("a=1&b=2"); got != 2 {
		t.Errorf("count=%d want 2", got)
	}
	if got := QueryParamCount("a=%zz"); got != -1 {
		t.Errorf("invalid count=%d want -1", got)
	}
}

func TestSanitizeResponseFramingHeaders(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Content-Type", "text/html")
	resp.Header.Add("Content-Length", "5")
	resp.Header.Add("Content-Length", "99")
	resp.Header.Set("Connection", "keep-alive, X-Internal")
	resp.Header.Set("X-Internal", "secret")
	resp.Header.Set("Transfer-Encoding", "chunked")
	resp.Header.Set("Keep-Alive", "timeout=5")

	SanitizeResponse(resp)

	if _, ok := resp.Header["Content-Length"]; ok {
		t.Errorf("conflicting Content-Length must be removed: %v", resp.Header.Values("Content-Length"))
	}
	for _, k := range []string{"Connection", "Transfer-Encoding", "Keep-Alive", "X-Internal"} {
		if resp.Header.Get(k) != "" {
			t.Errorf("%s must be removed", k)
		}
	}
	if resp.Header.Get("Content-Type") != "text/html" {
		t.Error("end-to-end header must survive")
	}
}

func TestSanitizeResponseSingleContentLength(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Content-Length", "42")
	SanitizeResponse(resp)
	if got := resp.Header.Get("Content-Length"); got != "42" {
		t.Errorf("valid Content-Length changed to %q", got)
	}

	resp.Header.Set("Content-Length", "fourty-two")
	SanitizeResponse(resp)
	if _, ok := resp.Header["Content-Length"]; ok {
		t.Error("non-decimal Content-Length must be removed")
	}
}

func TestSanitizeResponseTrailers(t *testing.T) {
	resp := &http.Response{Header: http.Header{}, Trailer: http.Header{}}
	for i := 0; i < MaxTrailers+50; i++ {
		resp.Trailer.Set("X-T-"+string(rune('A'+i%26))+string(rune('a'+i/26)), "v")
	}
	SanitizeResponse(resp)
	if len(resp.Trailer) != MaxTrailers {
		t.Errorf("trailers=%d want %d", len(resp.Trailer), MaxTrailers)
	}
}

func TestSanitizeResponseNil(t *testing.T) {
	SanitizeResponse(nil)
}

func TestSanitizeResponseKeepsUpgradeHeaders(t *testing.T) {
	// 101 协议切换必须保留 Connection/Upgrade，否则 WebSocket 被降级成 502。
	resp := &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: http.Header{}}
	resp.Header.Set("Connection", "Upgrade")
	resp.Header.Set("Upgrade", "websocket")
	SanitizeResponse(resp)
	if resp.Header.Get("Connection") != "Upgrade" || resp.Header.Get("Upgrade") != "websocket" {
		t.Errorf("101 响应头被误删: %v", resp.Header)
	}
}
