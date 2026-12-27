package unified

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gatewayhub/internal/updater"
)

// RunCUI 字符菜单界面（Console User Interface）：
// 编号菜单、逐步问答，适合脚本化/远程 SSH/无图形终端下完成全部配置工作。
func RunCUI(e *Engine, upd *updater.Manager, in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	for {
		p := e.Profile()
		st := e.Status()
		fmt.Fprintln(out, "\n╔══════════════════════════════════════════════════════════╗")
		fmt.Fprintln(out, "║  GatewayHub 统一网关 CUI  ·  Nginx / Caddy / Traefik      ║")
		fmt.Fprintln(out, "╚══════════════════════════════════════════════════════════╝")
		fmt.Fprintf(out, "  当前：%s   启用：%v   站点：%d   请求：%d\n",
			firstNonEmpty(p.Name, "未配置"), st.Enabled, len(p.Sites), st.Requests)
		fmt.Fprintln(out, "  [1] 导入并翻译配置（nginx.conf / Caddyfile / Traefik）")
		fmt.Fprintln(out, "  [2] 查看当前傻瓜式配置")
		fmt.Fprintln(out, "  [3] 应用 / 切换已保存配置")
		fmt.Fprintln(out, "  [4] 导出为 nginx / Caddy / Traefik")
		fmt.Fprintln(out, "  [5] 运行时状态与上游健康")
		fmt.Fprintln(out, "  [6] 停用统一配置（回落原生路由）")
		fmt.Fprintln(out, "  [7] 搜索配置（站点 / 域名 / 路径 / 上游 / 中间件）")
		fmt.Fprintln(out, "  [8] 检查并安装 GitHub Release 更新")
		fmt.Fprintln(out, "  [0] 退出")
		fmt.Fprint(out, "  请选择 > ")
		line, err := r.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		switch strings.TrimSpace(line) {
		case "1", "i", "I":
			cuiImport(e, r, in, out)
		case "2", "s", "S":
			if len(p.Sites) == 0 {
				fmt.Fprintln(out, "  尚未启用任何统一配置")
			} else {
				fmt.Fprintln(out, p.SimpleSummary())
			}
		case "3", "a", "A":
			cuiApplySaved(e, r, out)
		case "4", "e", "E":
			cuiExport(e, r, out)
		case "5", "t", "T":
			fmt.Fprint(out, formatStatus(st))
		case "6", "d", "D":
			_ = e.Deactivate()
			fmt.Fprintln(out, "  已停用，Web 常驻进程将在 2 秒内回落到原生路由")
		case "7", "/", "f", "F":
			cuiSearch(e, r, out)
		case "8", "u", "U":
			cuiUpdate(upd, r, out)
		case "0", "q", "Q", "exit":
			return nil
		default:
			fmt.Fprintln(out, "  无效选择")
		}
	}
}

func cuiPrompt(r *bufio.Reader, out io.Writer, label string) (string, error) {
	fmt.Fprint(out, "  "+label+" > ")
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), err
}

func cuiReadContent(r *bufio.Reader, in io.Reader, out io.Writer) (string, error) {
	fmt.Fprintln(out, "  输入文件路径，或直接粘贴配置（单独一行 EOF 结束）：")
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line != "" && line != "EOF" && !strings.ContainsAny(line, "{}:") {
		b, err := os.ReadFile(line)
		if err != nil {
			return "", fmt.Errorf("读取文件 %s 失败: %w", line, err)
		}
		return string(b), nil
	}
	var b strings.Builder
	if line != "" {
		b.WriteString(line + "\n")
		if line == "EOF" {
			return "", nil
		}
	}
	for {
		s, err := r.ReadString('\n')
		if strings.TrimSpace(s) == "EOF" {
			break
		}
		b.WriteString(s)
		if err != nil {
			break
		}
	}
	return b.String(), nil
}

func cuiImport(e *Engine, r *bufio.Reader, in io.Reader, out io.Writer) {
	fmt.Fprintln(out, "  语法：[0]自动 [1]nginx [2]caddy [3]traefik")
	choice, _ := cuiPrompt(r, out, "选择语法")
	format := map[string]string{"0": "auto", "1": "nginx", "2": "caddy", "3": "traefik", "": "auto"}[strings.ToLower(choice)]
	if format == "" {
		format = "auto"
	}
	content, err := cuiReadContent(r, in, out)
	if err != nil {
		fmt.Fprintln(out, "  错误:", err)
		return
	}
	res, err := Parse(content, format)
	if err != nil {
		fmt.Fprintln(out, "  解析失败:", err)
		return
	}
	fmt.Fprintf(out, "\n  --- 翻译报告（%s）---\n  %s\n", res.Report.Detected, res.Simple)
	if len(res.Report.Unsupported) > 0 {
		fmt.Fprintln(out, "  未识别指令："+strings.Join(res.Report.Unsupported, ", "))
	}
	if len(res.Report.Warnings) > 0 {
		fmt.Fprintln(out, "  提示："+strings.Join(res.Report.Warnings, "; "))
	}
	act, _ := cuiPrompt(r, out, "[1]立即应用并启用 [2]仅存为草稿 [0]取消")
	switch strings.TrimSpace(act) {
	case "1":
		if _, err := e.Apply(res.Profile, res.Report.Format, content, true); err != nil {
			fmt.Fprintln(out, "  应用失败:", err)
		} else {
			fmt.Fprintln(out, "  ✓ 已应用；Web 常驻进程将在 2 秒内热加载生效")
		}
	case "2":
		SaveDraft(e, res.Profile, res.Report.Format, content)
		fmt.Fprintln(out, "  ✓ 已存为草稿，可用 [3] 切换启用")
	}
}

func SaveDraft(e *Engine, p Profile, format, source string) error {
	if e.db == nil {
		return fmt.Errorf("未连接数据库")
	}
	p.Normalize()
	b, err := toJSON(p)
	if err != nil {
		return err
	}
	return e.db.Create(&unifiedProfileRecord{Name: p.Name, SourceFormat: format, Source: source, Config: string(b), Enabled: false}).Error
}

func cuiApplySaved(e *Engine, r *bufio.Reader, out io.Writer) {
	list, err := ListProfiles(e)
	if err != nil {
		fmt.Fprintln(out, "  错误:", err)
		return
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "  暂无已保存配置，请先导入 [1]")
		return
	}
	fmt.Fprintln(out, "  已保存配置：")
	for _, rec := range list {
		fmt.Fprintf(out, "    #%d  %s  [%s]  %s\n", rec.ID, rec.Name, rec.SourceFormat, enabledMark(rec.Enabled))
	}
	idStr, _ := cuiPrompt(r, out, "输入编号启用")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		fmt.Fprintln(out, "  无效编号")
		return
	}
	if err := ActivateProfile(e, uint(id)); err != nil {
		fmt.Fprintln(out, "  启用失败:", err)
		return
	}
	fmt.Fprintln(out, "  ✓ 已启用；Web 常驻进程将在 2 秒内热加载生效")
}

func cuiUpdate(upd *updater.Manager, r *bufio.Reader, out io.Writer) {
	if upd == nil {
		fmt.Fprintln(out, "  更新管理器未初始化")
		return
	}
	st, err := upd.Check()
	if err != nil {
		fmt.Fprintln(out, "  检查更新失败:", err)
		return
	}
	fmt.Fprintf(out, "\n  当前版本 %s · 最新版本 %s\n", st.CurrentVersion, st.LatestVersion)
	if st.AssetName != "" {
		fmt.Fprintf(out, "  适配产物：%s\n", st.AssetName)
	}
	if !st.UpdateAvailable {
		fmt.Fprintln(out, "  ✓ 已是最新版本")
		return
	}
	if st.ReleaseNotes != "" {
		fmt.Fprintln(out, "  更新说明："+trunc(st.ReleaseNotes, 300))
	}
	act, _ := cuiPrompt(r, out, "[1]立即安装更新 [0]取消")
	if strings.TrimSpace(act) != "1" {
		return
	}
	msg, err := upd.Install(nil)
	if err != nil {
		fmt.Fprintln(out, "  安装失败:", err)
		return
	}
	fmt.Fprintln(out, "  ✓ "+msg)
	restart, _ := cuiPrompt(r, out, "是否立即重启以生效 [y/N]")
	if strings.EqualFold(strings.TrimSpace(restart), "y") {
		if err := upd.Restart(); err != nil {
			fmt.Fprintln(out, "  重启失败:", err)
		}
	}
}

func cuiSearch(e *Engine, r *bufio.Reader, out io.Writer) {
	q, _ := cuiPrompt(r, out, "搜索关键词")
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	p := e.Profile()
	total := 0
	for i := range p.Sites {
		if !siteMatchesQuery(&p.Sites[i], &p, q) {
			continue
		}
		total++
		fmt.Fprintf(out, "\n  【%s】域名 %s · 监听 %s\n", p.Sites[i].Name, strings.Join(p.Sites[i].Hosts, ","), p.Sites[i].Listen)
		for _, rule := range p.Sites[i].Rules {
			line := describeRule(rule)
			if strings.Contains(strings.ToLower(line), strings.ToLower(q)) {
				fmt.Fprintf(out, "    ▸ %s\n", line)
			}
		}
	}
	fmt.Fprintf(out, "\n  共命中 %d 个站点\n", total)
}

func cuiExport(e *Engine, r *bufio.Reader, out io.Writer) {
	p := e.Profile()
	if len(p.Sites) == 0 {
		fmt.Fprintln(out, "  尚无配置可导出")
		return
	}
	fmt.Fprintln(out, "  导出格式：[1]nginx [2]caddy [3]traefik [4]simple [5]json")
	choice, _ := cuiPrompt(r, out, "选择格式")
	format := map[string]string{"1": "nginx", "2": "caddy", "3": "traefik", "4": "simple", "5": "json"}[strings.TrimSpace(choice)]
	if format == "" {
		fmt.Fprintln(out, "  无效选择")
		return
	}
	content, err := Export(p, format)
	if err != nil {
		fmt.Fprintln(out, "  导出失败:", err)
		return
	}
	path, _ := cuiPrompt(r, out, "保存文件路径（留空则预览）")
	if path != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			fmt.Fprintln(out, "  写入失败:", err)
		} else {
			fmt.Fprintln(out, "  ✓ 已写入 "+path)
		}
		return
	}
	lines := strings.Split(content, "\n")
	limit := 60
	if len(lines) < limit {
		limit = len(lines)
	}
	fmt.Fprintln(out, strings.Join(lines[:limit], "\n"))
	if len(lines) > limit {
		fmt.Fprintf(out, "  ... 共 %d 行，可指定文件路径保存完整内容\n", len(lines))
	}
}

func tuiImport(e *Engine, tty bool, out io.Writer) string {
	// 临时退出备用屏幕，让常规输入行可见
	fmt.Fprint(out, "\x1b[?1049l\x1b[?25h")
	defer fmt.Fprint(out, "\x1b[?25l\x1b[?1049h")
	r := bufio.NewReader(os.Stdin)
	fmt.Fprintln(out, "\n  === 导入配置（nginx / Caddy / Traefik）===")
	fmt.Fprintln(out, "  语法：[0]自动 [1]nginx [2]caddy [3]traefik（直接回车=自动）")
	choice, _ := cuiPrompt(r, out, "选择")
	format := map[string]string{"": "auto", "0": "auto", "1": "nginx", "2": "caddy", "3": "traefik"}[strings.ToLower(strings.TrimSpace(choice))]
	if format == "" {
		return "导入取消"
	}
	content, err := cuiReadContent(r, os.Stdin, out)
	if err != nil {
		return "读取失败：" + err.Error()
	}
	res, err := Parse(content, format)
	if err != nil {
		return "解析失败：" + err.Error()
	}
	fmt.Fprintln(out, "\n  --- 傻瓜式翻译结果 ---")
	fmt.Fprintln(out, res.Simple)
	if len(res.Report.Unsupported) > 0 {
		fmt.Fprintln(out, "  未识别："+strings.Join(res.Report.Unsupported, ", "))
	}
	act, _ := cuiPrompt(r, out, "[y]立即应用 / [d]存草稿 / [n]取消")
	switch strings.ToLower(strings.TrimSpace(act)) {
	case "y":
		if _, err := e.Apply(res.Profile, res.Report.Format, content, true); err != nil {
			return "应用失败：" + err.Error()
		}
		return "✓ 已应用并启用；Web 将在 2 秒内热加载"
	case "d":
		_ = SaveDraft(e, res.Profile, res.Report.Format, content)
		return "✓ 已存为草稿"
	}
	return "导入取消"
}

func tuiActivate(e *Engine, tty bool, out io.Writer) string {
	fmt.Fprint(out, "\x1b[?1049l\x1b[?25h")
	defer fmt.Fprint(out, "\x1b[?25l\x1b[?1049h")
	r := bufio.NewReader(os.Stdin)
	fmt.Fprintln(out, "\n  === 已保存配置 ===")
	fmt.Fprint(out, formatProfileList(e))
	idStr, _ := cuiPrompt(r, out, "输入编号启用")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return "无效编号"
	}
	if err := ActivateProfile(e, uint(id)); err != nil {
		return "启用失败：" + err.Error()
	}
	return "✓ 已启用；Web 将在 2 秒内热加载"
}

func tuiUpdate(e *Engine, upd *updater.Manager, out io.Writer) string {
	if upd == nil {
		return "更新管理器未初始化"
	}
	fmt.Fprint(out, "\x1b[?1049l\x1b[?25h")
	defer fmt.Fprint(out, "\x1b[?25l\x1b[?1049h")
	r := bufio.NewReader(os.Stdin)
	fmt.Fprintln(out, "\n  === GitHub Release 更新 ===")
	st, err := upd.Check()
	if err != nil {
		return "检查更新失败：" + err.Error()
	}
	fmt.Fprintf(out, "  当前版本 %s · 最新版本 %s\n", st.CurrentVersion, st.LatestVersion)
	if st.AssetName != "" {
		fmt.Fprintln(out, "  适配产物："+st.AssetName)
	}
	if !st.UpdateAvailable {
		return "✓ 已是最新版本 " + st.CurrentVersion
	}
	if st.ReleaseNotes != "" {
		fmt.Fprintln(out, "  更新说明："+trunc(st.ReleaseNotes, 300))
	}
	act, _ := cuiPrompt(r, out, "[1]立即安装 [0]取消")
	if strings.TrimSpace(act) != "1" {
		return "已取消更新"
	}
	msg, err := upd.Install(nil)
	if err != nil {
		return "安装失败：" + err.Error()
	}
	restart, _ := cuiPrompt(r, out, "立即重启生效 [y/N]")
	if strings.EqualFold(strings.TrimSpace(restart), "y") {
		if err := upd.Restart(); err != nil {
			return msg + "；重启失败：" + err.Error()
		}
		return "✓ " + msg + "；正在重启"
	}
	return "✓ " + msg + "（请手动重启）"
}

func tuiExport(e *Engine, tty bool, out io.Writer) string {
	fmt.Fprint(out, "\x1b[?1049l\x1b[?25h")
	defer fmt.Fprint(out, "\x1b[?25l\x1b[?1049h")
	r := bufio.NewReader(os.Stdin)
	p := e.Profile()
	if len(p.Sites) == 0 {
		return "尚无配置可导出"
	}
	fmt.Fprintln(out, "\n  导出：[1]nginx [2]caddy [3]traefik [4]simple [5]json")
	c, _ := cuiPrompt(r, out, "选择")
	format := map[string]string{"1": "nginx", "2": "caddy", "3": "traefik", "4": "simple", "5": "json"}[strings.TrimSpace(c)]
	if format == "" {
		return "导出取消"
	}
	content, err := Export(p, format)
	if err != nil {
		return "导出失败：" + err.Error()
	}
	path, _ := cuiPrompt(r, out, "保存路径（留空预览前 40 行）")
	if path != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "写入失败：" + err.Error()
		}
		return "✓ 已导出到 " + path
	}
	lines := strings.Split(content, "\n")
	n := 40
	if len(lines) < n {
		n = len(lines)
	}
	fmt.Fprintln(out, strings.Join(lines[:n], "\n"))
	if len(lines) > n {
		fmt.Fprintf(out, "... 共 %d 行\n", len(lines))
	}
	return "导出完成"
}

func yesNo(b bool) string {
	if b {
		return "启用"
	}
	return "停用"
}

func enabledMark(b bool) string {
	if b {
		return "★ 生效中"
	}
	return "草稿"
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
