package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"gatewayhub/internal/config"
	"gatewayhub/internal/updater"
	"gatewayhub/internal/version"
)

func updateHelp() string {
	return `GatewayHub 自动更新（GitHub Releases）

用法：gatewayhub update <check|install|status|rollback|restart> [flags]

  check     检查 GitHub 最新 Release 与当前平台产物
  install   下载最新单文件二进制、校验 SHA256 并替换（自动备份为 .bak）
  status    查看当前版本与更新状态
  rollback  从 .bak 恢复上一版本
  restart   拉起已安装的新版本进程

参数：
  -config <path>    配置文件路径（默认 config.yaml）
  -json             JSON 输出
  -restart          install 后立即重启
  -asset <name>     指定 Release 附件名

示例：
  gatewayhub update check
  gatewayhub update install -restart
  gatewayhub update rollback
`
}

func runUpdateCommand(args []string) error {
	cmd := "help"
	rest := args
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		cmd = strings.ToLower(a)
		rest = append(append([]string{}, args[:i]...), args[i+1:]...)
		break
	}
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	configPath := fs.String("config", "config.yaml", "配置文件路径")
	asJSON := fs.Bool("json", false, "JSON 输出")
	restart := fs.Bool("restart", false, "安装后立即重启")
	assetName := fs.String("asset", "", "指定附件名")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Print(updateHelp())
		return nil
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}
	upd := updater.New(cfg.Updater, version.Version)
	defer upd.Stop()

	switch cmd {
	case "status":
		st := upd.Status()
		if *asJSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		printUpdateStatus(st)
		return nil
	case "check":
		st, err := upd.Check()
		if err != nil {
			return err
		}
		if *asJSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		printUpdateStatus(*st)
		if st.ReleaseNotes != "" {
			fmt.Println("\n更新说明：\n" + st.ReleaseNotes)
		}
		return nil
	case "install":
		st, err := upd.Check()
		if err != nil {
			return err
		}
		if !st.UpdateAvailable {
			fmt.Printf("已是最新版本 %s\n", st.CurrentVersion)
			return nil
		}
		var asset *updater.Asset
		if *assetName != "" {
			rel, err := upd.LatestRelease()
			if err != nil {
				return err
			}
			for i := range rel.Assets {
				if strings.EqualFold(rel.Assets[i].Name, *assetName) {
					asset = &rel.Assets[i]
					break
				}
			}
			if asset == nil {
				return fmt.Errorf("未找到附件 %s", *assetName)
			}
		}
		msg, err := upd.Install(asset)
		if err != nil {
			return err
		}
		fmt.Println("✓ " + msg)
		if *restart {
			return upd.Restart()
		}
		return nil
	case "rollback":
		if err := upd.Rollback(); err != nil {
			return err
		}
		fmt.Println("✓ 已回滚到 .bak 备份，请重启生效")
		return nil
	case "restart":
		return upd.Restart()
	default:
		return fmt.Errorf("未知命令 %q，运行 gatewayhub update help 查看用法", cmd)
	}
}

func printUpdateStatus(st updater.Status) {
	state := "已是最新"
	if st.UpdateAvailable {
		state = "发现新版本"
	}
	fmt.Printf("当前版本：%s   最新版本：%s   %s\n", st.CurrentVersion, firstOrDash(st.LatestVersion), state)
	if st.AssetName != "" {
		fmt.Printf("适配产物：%s（%d 字节）\n", st.AssetName, st.AssetSize)
	}
	if st.ReleaseURL != "" {
		fmt.Println("Release：" + st.ReleaseURL)
	}
	if st.InstalledVersion != "" || st.RestartPending {
		fmt.Printf("已安装待重启：%s\n", firstOrDash(st.InstalledVersion))
	}
	if st.DevBinary {
		fmt.Println("提示：当前为 go run 开发模式，自更新需使用编译后的二进制")
	}
	if st.LastError != "" {
		fmt.Println("错误：" + st.LastError)
	}
}

func firstOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
