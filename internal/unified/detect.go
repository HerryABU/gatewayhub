package unified

import (
	"strings"
)

// DetectFormat 自动识别输入语法：nginx / caddy / traefik。
// 识别依据是各自独有的结构性标志，而不是单个关键词。
func DetectFormat(content string) string {
	s := strings.TrimSpace(content)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	score := map[string]int{"nginx": 0, "caddy": 0, "traefik": 0}

	if strings.Contains(low, "traefik.http.") || strings.Contains(low, "traefik.tcp.") {
		score["traefik"] += 10
	}
	if strings.Contains(low, "http:") && (strings.Contains(low, "routers:") || strings.Contains(low, "services:")) {
		score["traefik"] += 5
	}
	if strings.Contains(low, "[http.routers") || strings.Contains(low, "[entrypoints") {
		score["traefik"] += 6
	}
	if strings.Contains(low, "server_name") || strings.Contains(low, "proxy_pass") || strings.Contains(low, "location ") {
		score["nginx"] += 5
	}
	if strings.Contains(low, "events {") || strings.Contains(low, "http {") || strings.Contains(low, "upstream ") {
		score["nginx"] += 3
	}
	if strings.Contains(low, "reverse_proxy") || strings.Contains(low, "handle_path") || strings.Contains(low, "file_server") {
		score["caddy"] += 5
	}
	if strings.Contains(low, "redir ") || strings.Contains(low, "basic_auth") || strings.Contains(low, "tls internal") {
		score["caddy"] += 3
	}
	if strings.Contains(low, "respond ") || strings.Contains(low, "handle {") || strings.Contains(low, "encode gzip") || strings.Contains(low, "root *") {
		score["caddy"] += 3
	}
	if strings.HasPrefix(low, ":8080 ") {
		score["caddy"] += 2
	}

	best := "nginx"
	bestScore := -1
	for _, k := range []string{"nginx", "caddy", "traefik"} {
		if score[k] > bestScore {
			best, bestScore = k, score[k]
		}
	}
	if bestScore <= 0 {
		return ""
	}
	return best
}

// Parse 把任意一种语法解析为统一的傻瓜式 Profile。
// format 支持 auto / nginx / caddy / traefik，空值等同于 auto。
func Parse(content, format string) (*ParseResult, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" || format == "auto" {
		format = DetectFormat(content)
		if format == "" {
			return nil, &ParseError{Message: "无法自动识别配置语法，请手动选择 nginx / caddy / traefik"}
		}
	}
	var (
		p   Profile
		rep ParseReport
		err error
	)
	switch format {
	case "nginx", "ngx":
		format = "nginx"
		p, rep, err = ParseNginx(content)
	case "caddy", "caddyfile":
		format = "caddy"
		p, rep, err = ParseCaddyfile(content)
	case "traefik", "yaml", "toml", "labels":
		format = "traefik"
		p, rep, err = ParseTraefik(content)
	default:
		return nil, &ParseError{Message: "不支持的语法格式：" + format}
	}
	if err != nil {
		return nil, err
	}
	p.Normalize()
	rep.Format = format
	rep.Detected = DetectFormat(content)
	rep.Sites = len(p.Sites)
	rep.Rules = countRules(&p)
	rep.Upstreams = len(p.Upstreams)
	rep.Middlewares = len(p.Middlewares)
	return &ParseResult{Profile: p, Report: rep, Simple: p.SimpleSummary()}, nil
}

// ParseError 语法解析错误
type ParseError struct {
	Message string
	Line    int
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return e.Message + "（第 " + itoa(e.Line) + " 行）"
	}
	return e.Message
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func uniqStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
