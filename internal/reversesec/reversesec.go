// Package reversesec 提供反向代理链上的协议层纵深防御。
//
// 三条 2026 年 Go 反代 CVE 的根因都在「代理把上游输入原样透传给下游」：
//   - CVE-2026-78660：HTTP/2 transport 把上游畸形 framing 头（多重
//     Content-Length、Connection、Transfer-Encoding）透传给 HTTP/1 客户端 → 响应走私。
//   - CVE-2026-97047：恶意后端返回海量 trailer，HTTP/2 server 去重 O(N²) → CPU 耗尽。
//   - CVE-2026-39825：query 参数超过 urlmaxqueryparams 后 ParseQuery 失败，
//     Rewrite 看不到但 ReverseProxy 仍原样转发 → 参数走私绕过。
//
// 官方升级是根治；本包在升级之外加一层「不信任上游输入」的显式清理，
// 即便将来 Go 版本回退或配置漏改，也不会把畸形头/隐藏参数放行。
package reversesec

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MaxQueryParams 与 net/url 的 defaultMaxParams 对齐。
// 超过这个数量的 query 不再信任，避免 ParseQuery 截断造成「Rewrite 看不见」的参数。
const MaxQueryParams = 10000

// MaxTrailers 是允许转发到客户端的 trailer 上限。
// 正常 HTTP 应用几乎不会用到 64 个以上的 trailer；截断后既不影响业务，
// 又把 CVE-2026-97047 的 O(N²) 输入规模钉死在常数级。
const MaxTrailers = 64

// CleanQuery 把原始 query 解析后重新编码，保证「Rewrite 看到的」与
// 「真正转发给后端的」是同一份参数。
//
// 关键点：url.ParseQuery 在参数超过 MaxQueryParams（或遇到 %zz 这类非法转义）
// 时会返回错误，此时直接返回空串。Go 1.26.3+ 的 ReverseProxy 也是这么做的——
// 宁可丢掉整个 query，也不能让未解析的参数绕过 Rewrite 被偷传。
func CleanQuery(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	// ParseQuery 可能只返回部分值（GODEBUG=urlmaxqueryparams 调低时），
	// 重编码后只保留它真正解析出来的部分，多余参数自然消失。
	return vals.Encode()
}

// QueryParamCount 返回 query 中「能被 ParseQuery 解析」的参数个数。
// 供入口处做超限时拒绝（400）用；解析失败返回 -1。
func QueryParamCount(raw string) int {
	if raw == "" {
		return 0
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return -1
	}
	return len(vals)
}

// hopByHopHeaders 是 RFC 7230 规定的逐跳头，代理不得转发。
// 其中 Connection / Transfer-Encoding / Keep-Alive 正是响应走私的关键载体。
var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

// SanitizeResponse 在代理把上游响应交给客户端之前清理协议层输入。
// 应在 ModifyResponse 的开头调用（改写逻辑随后会重设正确的 Content-Length）。
func SanitizeResponse(resp *http.Response) {
	if resp == nil {
		return
	}
	// 101 是协议切换响应：Connection/Upgrade 是完成切换必需的逐跳头，
	// 且该响应不携带 body、没有走私载体，官方修复也已在 transport 层生效。
	// 这里必须放行，否则 WebSocket 升级会被降级成 502。
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return
	}
	h := resp.Header
	if h == nil {
		return
	}

	// Connection 里逐项列出的头也属于逐跳头，先收集再删，避免边遍历边改。
	var named []string
	for _, v := range h.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if t := strings.TrimSpace(token); t != "" {
				named = append(named, t)
			}
		}
	}
	for _, k := range hopByHopHeaders {
		h.Del(k)
	}
	for _, k := range named {
		h.Del(k)
	}

	// Content-Length：只接受「单一、纯十进制」的取值。
	// 多重/冲突/非数字取值是 HTTP/1 与 HTTP/2 对响应边界判定分歧的根源。
	cls := h.Values("Content-Length")
	if len(cls) != 1 || !isDecimal(cls[0]) {
		h.Del("Content-Length")
	} else {
		h.Set("Content-Length", cls[0])
	}

	// trailer 截断：把 CVE-2026-97047 的 O(N²) 规模钉死在常数级。
	if len(resp.Trailer) > MaxTrailers {
		kept := make(http.Header, MaxTrailers)
		n := 0
		for k, v := range resp.Trailer {
			if n >= MaxTrailers {
				break
			}
			kept[k] = v
			n++
		}
		resp.Trailer = kept
	}
}

func isDecimal(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
