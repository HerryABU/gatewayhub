package unified

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"gatewayhub/internal/updater"
)

func nowPlusMs(ms int64) time.Time { return time.Now().Add(time.Duration(ms) * time.Millisecond) }
func zeroTime() time.Time          { return time.Time{} }

var errTUICancel = errors.New("tui input cancelled")

// RunTUI 全屏键盘终端界面（Terminal User Interface）。
// 真实 TTY 下启用 raw 模式与备用屏幕；按 / 可全文搜索站点、域名、路径、上游与中间件。
// 非 TTY 输入时退化为单键命令行模式，便于自动化验证。
func RunTUI(e *Engine, upd *updater.Manager, in io.Reader, out io.Writer) error {
	f, isFile := in.(*os.File)
	tty := isFile && term.IsTerminal(int(f.Fd()))
	var restore func()
	if tty {
		old, err := term.MakeRaw(int(f.Fd()))
		if err != nil {
			tty = false
		} else {
			restore = func() { _ = term.Restore(int(f.Fd()), old) }
			defer restore()
		}
	}
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(out, "\x1b[?25h\x1b[?1049l\x1b[0m")

	lineReader := bufio.NewReader(in)
	s := &tuiSession{
		e:   e,
		upd: upd,
		out: out,
		readKey: func() (string, error) {
			if tty {
				buf := make([]byte, 8)
				n, err := f.Read(buf)
				if err != nil {
					return "", err
				}
				return string(buf[:n]), nil
			}
			line, err := lineReader.ReadString('\n')
			return strings.TrimSpace(line), err
		},
		readLine: func(prompt string) (string, error) {
			if tty {
				return rawReadLine(f, out, prompt)
			}
			fmt.Fprint(out, prompt)
			line, err := lineReader.ReadString('\n')
			return strings.TrimSpace(line), err
		},
		message: "按 / 搜索 · i 导入 · a 启用 · e 导出 · u 更新 · s 状态 · d 停用 · q 退出",
	}
	return s.loop()
}

func rawReadLine(f *os.File, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	var b []byte
	one := make([]byte, 1)
	for {
		_, err := f.Read(one)
		if err != nil {
			return "", err
		}
		c := one[0]
		switch {
		case c == '\r' || c == '\n':
			fmt.Fprint(out, "\r\n")
			return string(b), nil
		case c == 27: // Esc 或方向键序列，消费后续但不退出搜索
			buf := make([]byte, 4)
			_ = f.SetReadDeadline(nowPlusMs(30))
			n, _ := f.Read(buf)
			_ = f.SetReadDeadline(zeroTime())
			if n > 0 && buf[0] == '[' {
				continue
			}
			return "", errTUICancel
		case c == 3:
			return "", errTUICancel
		case c == 127 || c == 8:
			if len(b) > 0 {
				b = b[:len(b)-1]
				fmt.Fprint(out, "\b \b")
			}
		default:
			b = append(b, c)
			_, _ = out.Write(one)
		}
	}
}

type tuiSite struct {
	index int
	site  Site
}

type tuiSession struct {
	e        *Engine
	upd      *updater.Manager
	out      io.Writer
	readKey  func() (string, error)
	readLine func(prompt string) (string, error)
	selected int
	query    string
	message  string
}

// siteMatchesQuery 搜索站点名、监听、域名、规则路径/目标、上游地址与中间件名
func siteMatchesQuery(s *Site, p *Profile, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	hay := []string{s.Name, s.Listen}
	hay = append(hay, s.Hosts...)
	hay = append(hay, s.Middlewares...)
	for _, r := range s.Rules {
		hay = append(hay, r.Name, r.Match.Path, r.Target, r.Upstream, r.Action)
		hay = append(hay, r.Middlewares...)
		if r.Redirect != nil {
			hay = append(hay, r.Redirect.URL)
		}
		if r.Rewrite != nil {
			hay = append(hay, r.Rewrite.StripPrefix, r.Rewrite.Prefix, r.Rewrite.Pattern)
		}
		if r.Headers != nil {
			for k, v := range r.Headers.Request {
				hay = append(hay, k, v)
			}
			for k, v := range r.Headers.Response {
				hay = append(hay, k, v)
			}
		}
	}
	for _, name := range appendUnique(append([]string{}, s.Middlewares...), ruleMiddlewareNames(s)...) {
		hay = append(hay, name)
		for _, m := range p.Middlewares {
			if m.Name == name {
				hay = append(hay, m.Type, m.Rate, m.Realm)
				hay = append(hay, m.CIDRs...)
			}
		}
	}
	for _, u := range p.Upstreams {
		if u.Name == "" || strings.Contains(strings.ToLower(strings.Join(hay, " ")), strings.ToLower(u.Name)) {
			hay = append(hay, u.Name)
			for _, srv := range u.Servers {
				hay = append(hay, srv.URL)
			}
		}
	}
	for _, part := range hay {
		if strings.Contains(strings.ToLower(part), q) {
			return true
		}
	}
	return false
}

func ruleMiddlewareNames(s *Site) []string {
	var out []string
	for _, r := range s.Rules {
		out = append(out, r.Middlewares...)
	}
	return out
}

func (s *tuiSession) filtered() []tuiSite {
	p := s.e.Profile()
	var out []tuiSite
	for i := range p.Sites {
		if siteMatchesQuery(&p.Sites[i], &p, s.query) {
			out = append(out, tuiSite{index: i, site: p.Sites[i]})
		}
	}
	return out
}

func (s *tuiSession) loop() error {
	for {
		s.draw()
		key, err := s.readKey()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		items := s.filtered()
		switch {
		case strings.Contains(key, "\x1b[A") || strings.EqualFold(key, "k"):
			if s.selected > 0 {
				s.selected--
			}
			s.message = "↑ 切换选中站点"
		case strings.Contains(key, "\x1b[B") || strings.EqualFold(key, "j"):
			if s.selected < len(items)-1 {
				s.selected++
			}
			s.message = "↓ 切换选中站点"
		case key == "/" || strings.EqualFold(key, "f"):
			s.doSearch()
		case key == "\x1b" || strings.EqualFold(key, "c"):
			s.query = ""
			s.selected = 0
			s.message = "已清除搜索"
		case strings.EqualFold(key, "q") || key == "\x03":
			return nil
		case strings.EqualFold(key, "i"):
			s.message = tuiImport(s.e, false, s.out)
		case strings.EqualFold(key, "a"):
			s.message = tuiActivate(s.e, false, s.out)
		case strings.EqualFold(key, "e"):
			s.message = tuiExport(s.e, false, s.out)
		case strings.EqualFold(key, "u"):
			s.message = tuiUpdate(s.e, s.upd, s.out)
		case strings.EqualFold(key, "s"):
			s.message = "状态：" + strings.ReplaceAll(strings.TrimSpace(formatStatus(s.e.Status())), "\n", " | ")
		case strings.EqualFold(key, "d"):
			_ = s.e.Deactivate()
			s.message = "已停用统一配置（Web 常驻进程 2 秒内回落原生路由）"
		case strings.EqualFold(key, "r") || key == "":
			s.message = "已刷新"
		default:
			s.message = "未知按键：" + strings.TrimSpace(key)
		}
	}
}

func (s *tuiSession) doSearch() {
	fmt.Fprint(s.out, "\x1b[H\x1b[2J")
	fmt.Fprintln(s.out, "\x1b[1;36m  GatewayHub TUI · 全文搜索\x1b[0m")
	fmt.Fprintln(s.out, "  可搜索：站点名 / 域名 / 路径 / 上游 / 中间件 / 响应头（Esc 取消）")
	text, err := s.readLine("  搜索 > ")
	if err != nil && err != errTUICancel {
		s.message = "搜索输入错误：" + err.Error()
		return
	}
	if err == errTUICancel {
		s.message = "已取消搜索"
		return
	}
	s.query = strings.TrimSpace(text)
	s.selected = 0
	if s.query == "" {
		s.message = "已清除搜索，显示全部"
		return
	}
	n := len(s.filtered())
	s.message = fmt.Sprintf("搜索「%s」命中 %d 个站点（Esc/c 清除）", s.query, n)
}

func (s *tuiSession) draw() {
	p := s.e.Profile()
	st := s.e.Status()
	items := s.filtered()
	if s.selected >= len(items) {
		s.selected = len(items) - 1
	}
	if s.selected < 0 {
		s.selected = 0
	}
	fmt.Fprint(s.out, "\x1b[H\x1b[2J")
	fmt.Fprintln(s.out, "\x1b[1;36m  GatewayHub 统一网关 TUI   │   Nginx · Caddy · Traefik → 傻瓜式配置\x1b[0m")
	fmt.Fprintln(s.out, "  ┌───────────────────────────────┬──────────────────────────────────────────────┐")
	title := "站点列表（↑↓ 选择 · / 搜索）"
	if s.query != "" {
		title = fmt.Sprintf("搜索「%s」(%d)", trunc(s.query, 14), len(items))
	}
	fmt.Fprintf(s.out, "  │ %-29s │ 状态：%s   请求：%d   重载：%d       │\n",
		title, yesNo(st.Enabled), st.Requests, st.Reloads)
	fmt.Fprintln(s.out, "  ├───────────────────────────────┼──────────────────────────────────────────────┤")
	if len(items) == 0 {
		msg := "（尚未配置，按 i 导入）"
		if s.query != "" {
			msg = "（无匹配结果，按 Esc 清除）"
		}
		fmt.Fprintln(s.out, "  │ "+padRight(msg, 29)+" │  支持 nginx.conf / Caddyfile / Traefik YAML  │")
		fmt.Fprintln(s.out, "  │                               │  按 / 搜索站点、路径、上游与中间件           │")
	} else {
		for i, item := range items {
			mark := "  "
			if i == s.selected {
				mark = "\x1b[1;36m▸ \x1b[0m"
			}
			label := trunc(firstNonEmpty(item.site.Name, fmt.Sprintf("site-%d", item.index+1)), 25)
			detail := ""
			if i == s.selected {
				detail = renderSiteDetail(&p.Sites[item.index], &p, s.query)
			}
			lines := []string{""}
			if detail != "" {
				lines = strings.Split(strings.TrimSuffix(detail, "\n"), "\n")
			}
			for li, line := range lines {
				left := "  │                               │"
				if li == 0 {
					left = fmt.Sprintf("  │ %s%-27s │", mark, label)
				}
				fmt.Fprintf(s.out, "%s %s\n", left, trunc(line, 46))
			}
		}
		for i := len(items); i < 8; i++ {
			fmt.Fprintln(s.out, "  │                               │                                              │")
		}
	}
	fmt.Fprintln(s.out, "  └───────────────────────────────┴──────────────────────────────────────────────┘")
	fmt.Fprintf(s.out, "  \x1b[1;32m%s\x1b[0m\n", trunc(s.message, 100))
	fmt.Fprint(s.out, "  [/]搜索  [i]导入  [a]启用  [e]导出  [u]更新  [s]状态  [d]停用  [↑↓]切换  [q]退出  > ")
}

func padRight(s string, n int) string {
	r := []rune(s)
	for len(r) < n {
		r = append(r, ' ')
	}
	return string(r[:n])
}

func renderSiteDetail(site *Site, p *Profile, query string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("域名 %s  监听 %s\n", strings.Join(site.Hosts, ","), firstNonEmpty(site.Listen, "继承")))
	for _, r := range site.Rules {
		line := describeRule(r)
		if query != "" && strings.Contains(strings.ToLower(line), strings.ToLower(query)) {
			line = "\x1b[1;33m" + line + "\x1b[0m"
		}
		b.WriteString("  " + trunc(line, 42) + "\n")
	}
	var refs []string
	for _, r := range site.Rules {
		if r.Upstream != "" {
			refs = appendUnique(refs, r.Upstream)
		}
	}
	if len(refs) > 0 {
		b.WriteString("  上游：" + strings.Join(refs, ", ") + "\n")
	} else if len(p.Upstreams) > 0 {
		b.WriteString("  上游共 " + strconv.Itoa(len(p.Upstreams)) + " 组\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}
