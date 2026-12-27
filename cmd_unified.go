package main

// 统一网关离线配置命令（无需 WebUI，Web 控制台常驻并自动热加载）：
//
//   gatewayhub unified <command> [flags]      # 或别名 gatewayhub ngx
//
//   parse      解析 nginx/Caddy/Traefik 配置为傻瓜式配置（只读，不写库）
//   import     解析并保存为草稿（--apply 直接启用）
//   apply      启用草稿 / 直接导入并启用（--file）
//   list       列出已保存配置
//   show       查看当前生效的傻瓜式配置
//   export     导出为 nginx / caddy / traefik / simple / json
//   validate   校验配置引用完整性
//   status     查看运行时状态与上游健康
//   deactivate 停用统一配置（回落原生路由）
//   cui        编号菜单式字符终端配置（含 [7] 搜索）
//   tui        全屏键盘终端界面（含 / 全文搜索）
//   help       帮助
//
// 公共参数：-config <path> -format auto|nginx|caddy|traefik -file <path> -text <content>
//           -name <name> -json -dry-run

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gatewayhub/internal/config"
	"gatewayhub/internal/database"
	"gatewayhub/internal/models"
	"gatewayhub/internal/unified"
	"gatewayhub/internal/updater"
	"gatewayhub/internal/version"
)

func unifiedHelp() string {
	return `GatewayHub 统一网关 CLI / CUI / TUI（Web 控制台常驻，终端修改自动热加载）

用法：gatewayhub unified <command> [flags]   （别名：gatewayhub ngx）

命令：
  parse       把 nginx.conf / Caddyfile / Traefik 配置翻译为傻瓜式配置（不写库）
  import      解析并保存为草稿；加 -apply 直接启用
  apply       启用指定编号草稿（-id），或 -file 直接导入并启用
  list        列出已保存配置
  show        查看当前生效的傻瓜式配置
  export      导出当前配置为 nginx / caddy / traefik / simple / json
  validate    校验配置（引用完整性、上游地址、限流语法）
  status      查看运行时指标与上游节点健康
  deactivate  停用统一配置，回落 GatewayHub 原生路由
  cui         字符菜单界面（编号问答，SSH/脚本友好；[7] 搜索配置）
  tui         全屏键盘终端界面（↑↓ 选择、/ 全文搜索、i 导入、a 启用、e 导出、q 退出）

参数：
  -config <path>   配置文件路径（默认 config.yaml）
  -format <name>   auto / nginx / caddy / traefik / simple / json
  -file <path>     配置文件路径（parse/import/apply/export 输出路径）
  -text <string>   直接传入配置内容（与 -file 二选一）
  -name <name>     配置名称
  -id <num>        草稿编号（apply）
  -json            以 JSON 输出（parse/status）
  -dry-run         只预览不落库
  -apply           import 时立即启用

示例：
  gatewayhub ngx parse -file /etc/nginx/nginx.conf
  gatewayhub ngx import -file Caddyfile -apply
  gatewayhub ngx apply -id 3
  gatewayhub ngx export -format traefik -file traefik.yaml
  gatewayhub ngx tui
`
}

func splitUnifiedArgs(args []string) (string, []string) {
	strFlags := map[string]bool{
		"-config": true, "--config": true, "-format": true, "--format": true,
		"-file": true, "--file": true, "-text": true, "--text": true,
		"-name": true, "--name": true, "-id": true, "--id": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			key := strings.SplitN(a, "=", 2)[0]
			if strFlags[key] && !strings.Contains(a, "=") {
				i++
			}
			continue
		}
		flags := append([]string{}, args[:i]...)
		flags = append(flags, args[i+1:]...)
		return strings.ToLower(a), flags
	}
	return "help", args
}

func runUnifiedCommand(args []string) error {
	cmd, flags := splitUnifiedArgs(args)
	fs := flag.NewFlagSet("unified", flag.ContinueOnError)
	configPath := fs.String("config", "config.yaml", "配置文件路径")
	format := fs.String("format", "auto", "输入/输出语法格式")
	file := fs.String("file", "", "配置文件路径")
	text := fs.String("text", "", "直接传入配置内容")
	name := fs.String("name", "", "配置名称")
	idStr := fs.String("id", "", "草稿编号")
	asJSON := fs.Bool("json", false, "JSON 输出")
	dryRun := fs.Bool("dry-run", false, "仅预览")
	apply := fs.Bool("apply", false, "导入后立即启用")
	if err := fs.Parse(flags); err != nil {
		return err
	}

	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Print(unifiedHelp())
		return nil
	}

	needDB := cmd != "parse" && cmd != "validate"
	var eng *unified.Engine
	var upd *updater.Manager
	if needDB {
		cfg, err := config.Load(*configPath)
		if err != nil {
			return fmt.Errorf("加载配置失败: %w", err)
		}
		db, err := database.Init(&cfg.Database)
		if err != nil {
			return fmt.Errorf("初始化数据库失败: %w", err)
		}
		eng = unified.NewEngine(db)
		defer eng.Stop()
		upd = updater.New(cfg.Updater, version.Version)
		defer upd.Stop()
	}

	readSource := func() (string, error) {
		if *text != "" {
			return *text, nil
		}
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				return "", err
			}
			return string(b), nil
		}
		info, err := os.Stdin.Stat()
		if err == nil && (info.Mode()&os.ModeCharDevice) == 0 {
			b, err := io.ReadAll(os.Stdin)
			return string(b), err
		}
		return "", fmt.Errorf("请通过 -file、-text 或标准输入提供配置内容")
	}

	switch cmd {
	case "parse", "translate":
		src, err := readSource()
		if err != nil {
			return err
		}
		res, err := unified.Parse(src, *format)
		if err != nil {
			return err
		}
		if *asJSON {
			b, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("语法：%s（识别：%s）\n", res.Report.Format, res.Report.Detected)
		fmt.Printf("站点 %d · 规则 %d · 上游 %d · 中间件 %d\n",
			res.Report.Sites, res.Report.Rules, res.Report.Upstreams, res.Report.Middlewares)
		fmt.Println("\n──────── 傻瓜式配置 ────────")
		fmt.Println(res.Simple)
		if len(res.Report.Supported) > 0 {
			fmt.Println("已翻译：" + strings.Join(res.Report.Supported, ", "))
		}
		if len(res.Report.Unsupported) > 0 {
			fmt.Println("未识别：" + strings.Join(res.Report.Unsupported, ", "))
		}
		if len(res.Report.Warnings) > 0 {
			fmt.Println("提示：" + strings.Join(res.Report.Warnings, "; "))
		}
		return nil

	case "validate":
		src, err := readSource()
		if err != nil {
			return err
		}
		res, err := unified.Parse(src, *format)
		if err != nil {
			return err
		}
		res.Profile.Normalize()
		errs := res.Profile.Validate()
		if len(errs) == 0 {
			fmt.Println("✓ 校验通过：" + res.Simple)
			return nil
		}
		for _, e := range errs {
			fmt.Println("✗ " + e)
		}
		return fmt.Errorf("共 %d 处配置错误", len(errs))

	case "import":
		src, err := readSource()
		if err != nil {
			return err
		}
		res, err := unified.Parse(src, *format)
		if err != nil {
			return err
		}
		if *name != "" {
			res.Profile.Name = *name
		}
		if errs := res.Profile.Validate(); len(errs) > 0 {
			return fmt.Errorf("配置校验失败：%s", strings.Join(errs, "; "))
		}
		if *dryRun {
			fmt.Println("[dry-run] " + res.Simple)
			return nil
		}
		if *apply {
			summary, err := eng.Apply(res.Profile, res.Report.Format, src, true)
			if err != nil {
				return err
			}
			fmt.Println("✓ 已导入并启用：\n" + summary)
		} else {
			if err := unified.SaveDraft(eng, res.Profile, res.Report.Format, src); err != nil {
				return err
			}
			fmt.Println("✓ 已保存为草稿（用 unified apply -id <编号> 启用）")
		}
		fmt.Println("Web 控制台常驻运行，配置将在 2 秒内自动热加载生效")
		return nil

	case "apply":
		if *file != "" || *text != "" {
			src, err := readSource()
			if err != nil {
				return err
			}
			res, err := unified.Parse(src, *format)
			if err != nil {
				return err
			}
			if *name != "" {
				res.Profile.Name = *name
			}
			if *dryRun {
				fmt.Println("[dry-run] " + res.Simple)
				return nil
			}
			summary, err := eng.Apply(res.Profile, res.Report.Format, src, true)
			if err != nil {
				return err
			}
			fmt.Println("✓ 已应用并启用：\n" + summary)
			fmt.Println("Web 控制台常驻运行，配置将在 2 秒内自动热加载生效")
			return nil
		}
		id, err := strconv.ParseUint(*idStr, 10, 64)
		if err != nil || id == 0 {
			return fmt.Errorf("请指定 -id <草稿编号> 或 -file <配置文件>")
		}
		if *dryRun {
			rec, err := unified.LoadProfileRecord(eng, uint(id))
			if err != nil {
				return err
			}
			var p unified.Profile
			if err := json.Unmarshal([]byte(rec.Config), &p); err != nil {
				return err
			}
			fmt.Println("[dry-run] " + p.SimpleSummary())
			return nil
		}
		if err := unified.ActivateProfile(eng, uint(id)); err != nil {
			return err
		}
		fmt.Printf("✓ 已启用配置 #%d；Web 常驻进程将在 2 秒内热加载生效\n", id)
		return nil

	case "list":
		rows, err := unified.ListProfiles(eng)
		if err != nil {
			return err
		}
		if *asJSON {
			b, _ := json.MarshalIndent(rows, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		if len(rows) == 0 {
			fmt.Println("暂无已保存配置")
			return nil
		}
		fmt.Printf("%-5s %-30s %-10s %-10s %s\n", "ID", "名称", "来源", "状态", "更新时间")
		for _, r := range rows {
			state := "草稿"
			if r.Enabled {
				state = "★生效中"
			}
			fmt.Printf("%-5d %-30s %-10s %-10s %s\n", r.ID, trunc(r.Name, 30), r.SourceFormat, state, r.UpdatedAt)
		}
		return nil

	case "show":
		p := eng.Profile()
		if !eng.Enabled() {
			fmt.Println("当前未启用统一配置（使用 GatewayHub 原生路由）")
			return nil
		}
		if strings.EqualFold(*format, "json") {
			b, _ := json.MarshalIndent(p, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Println(p.SimpleSummary())
		return nil

	case "export":
		p := eng.Profile()
		if !eng.Enabled() {
			return fmt.Errorf("当前没有启用的统一配置可导出")
		}
		if *idStr != "" {
			id, err := strconv.ParseUint(*idStr, 10, 64)
			if err != nil {
				return err
			}
			rec, err := unified.LoadProfileRecord(eng, uint(id))
			if err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(rec.Config), &p); err != nil {
				return err
			}
		}
		out, err := unified.Export(p, *format)
		if err != nil {
			return err
		}
		if *file != "" {
			if err := os.WriteFile(*file, []byte(out), 0o644); err != nil {
				return err
			}
			fmt.Printf("✓ 已导出 %s 到 %s\n", *format, *file)
			return nil
		}
		fmt.Print(out)
		return nil

	case "status":
		st := eng.Status()
		if *asJSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		fmt.Printf("启用=%v  配置=%s  请求=%d  错误=%d  重载=%d\n",
			st.Enabled, st.Profile, st.Requests, st.Errors, st.Reloads)
		for _, u := range st.Upstreams {
			fmt.Printf("  上游 %s（%s）\n", u.Name, u.Strategy)
			for _, s := range u.Servers {
				state := "UP"
				if s.Down || s.Unhealthy {
					state = "DOWN"
				}
				fmt.Printf("    %-34s %-5s 权重=%d 命中=%d 活跃=%d\n", s.URL, state, s.Weight, s.Hits, s.Active)
			}
		}
		return nil

	case "deactivate", "off", "disable":
		if err := eng.Deactivate(); err != nil {
			return err
		}
		fmt.Println("✓ 已停用统一配置；Web 常驻进程将在 2 秒内回落原生路由")
		return nil

	case "cui":
		return unified.RunCUI(eng, upd, os.Stdin, os.Stdout)

	case "tui":
		return unified.RunTUI(eng, upd, os.Stdin, os.Stdout)

	default:
		return fmt.Errorf("未知命令 %q，运行 gatewayhub unified help 查看用法", cmd)
	}
}

// 确保 models 包在 CLI 路径中已被引用（配置表由 database.Init 自动迁移）
var _ = models.UnifiedProfile{}
