// Package updater 实现从 GitHub Releases 自动拉取当前平台最新单文件二进制并自更新。
//
// 发布产物命名与 build-all.ps1 / .github/workflows/release.yml 严格对齐：
//   gatewayhub-win-x64.exe / gatewayhub-linux-x64 / gatewayhub-mac-arm64 等。
//
// Windows 下不能覆盖正在运行的 exe，但可以重命名它：因此升级采用
//   exe → exe.bak（备份），exe.update → exe（新版本），随后重启进程。
package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"gatewayhub/internal/config"
)

// Asset GitHub Release 附件
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"` // 形如 sha256:<hex>
}

// Release GitHub Release 信息
type Release struct {
	TagName     string  `json:"tag_name"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	HTMLURL     string  `json:"html_url"`
	PublishedAt string  `json:"published_at"`
	Assets      []Asset `json:"assets"`
}

// Status 对外展示的更新状态（不含任何 Token）
type Status struct {
	CurrentVersion   string `json:"current_version"`
	LatestVersion    string `json:"latest_version,omitempty"`
	UpdateAvailable  bool   `json:"update_available"`
	ReleaseName      string `json:"release_name,omitempty"`
	ReleaseNotes     string `json:"release_notes,omitempty"`
	ReleaseURL       string `json:"release_url,omitempty"`
	PublishedAt      string `json:"published_at,omitempty"`
	AssetName        string `json:"asset_name,omitempty"`
	AssetSize        int64  `json:"asset_size,omitempty"`
	CheckedAt        string `json:"checked_at,omitempty"`
	LastError        string `json:"last_error,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	RestartPending   bool   `json:"restart_pending"`
	AutoUpdate       bool   `json:"auto_update"`
	DevBinary        bool   `json:"dev_binary"`
}

// Manager 更新管理器
type Manager struct {
	cfg      config.UpdaterConfig
	version  string
	client   *http.Client
	mu       sync.Mutex
	status   Status
	stop     chan struct{}
	onUpdate func() // 自动更新完成后触发（如优雅关闭 HTTP 并拉起新进程）
	exePath  string
	exeErr   error
}

// New 创建更新管理器
func New(cfg config.UpdaterConfig, currentVersion string) *Manager {
	if cfg.Repo == "" {
		cfg.Repo = "HerryABU/gatewayhub"
	}
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.github.com"
	}
	if cfg.IntervalHours <= 0 {
		cfg.IntervalHours = 6
	}
	if cfg.Token == "" {
		cfg.Token = os.Getenv("GITHUB_TOKEN")
	}
	exe, err := os.Executable()
	if err == nil {
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = resolved
		}
	}
	return &Manager{
		cfg:     cfg,
		version: currentVersion,
		client:  &http.Client{Timeout: 30 * time.Second},
		stop:    make(chan struct{}),
		exePath: exe,
		exeErr:  err,
		status:  Status{CurrentVersion: currentVersion, AutoUpdate: cfg.AutoUpdate, DevBinary: isDevBinary(exe)},
	}
}

// SetOnUpdated 注册自动更新完成回调（用于主进程优雅重启）
func (m *Manager) SetOnUpdated(fn func()) {
	m.onUpdate = fn
}

// Status 返回当前更新状态
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Check 查询 GitHub Releases latest，比对版本并挑选当前平台产物
func (m *Manager) Check() (*Status, error) {
	rel, err := m.fetchLatest()
	if err != nil {
		m.mu.Lock()
		m.status.LastError = err.Error()
		m.status.CheckedAt = time.Now().Format(time.RFC3339)
		m.mu.Unlock()
		return nil, err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	asset, assetErr := SelectAsset(rel.Assets, runtime.GOOS, runtime.GOARCH, os.Getenv("GOARM"))
	m.mu.Lock()
	s := &m.status
	s.LatestVersion = latest
	s.ReleaseName = rel.Name
	s.ReleaseNotes = trimNotes(rel.Body)
	s.ReleaseURL = rel.HTMLURL
	s.PublishedAt = rel.PublishedAt
	s.CheckedAt = time.Now().Format(time.RFC3339)
	s.LastError = ""
	s.UpdateAvailable = CompareVersions(latest, m.version) > 0
	if asset != nil {
		s.AssetName = asset.Name
		s.AssetSize = asset.Size
	} else if assetErr != nil {
		s.LastError = assetErr.Error()
	}
	snapshot := *s
	m.mu.Unlock()
	return &snapshot, nil
}

// LatestRelease 返回 GitHub 最新 Release 原始数据（供前端选择指定产物）
func (m *Manager) LatestRelease() (*Release, error) {
	return m.fetchLatest()
}

func (m *Manager) fetchLatest() (*Release, error) {
	url := strings.TrimRight(m.cfg.APIBase, "/") + "/repos/" + m.cfg.Repo + "/releases/latest"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "GatewayHub-Updater/"+m.version)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if m.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+m.cfg.Token)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("访问 GitHub 失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("仓库 %s 暂无 Release", m.cfg.Repo)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("GitHub 返回 %d: %s", resp.StatusCode, msg)
	}
	var rel Release
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, fmt.Errorf("解析 Release 失败: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("Release 缺少 tag_name")
	}
	return &rel, nil
}

// Install 下载当前平台最新二进制、校验 SHA256 并替换运行中的程序
func (m *Manager) Install(asset *Asset) (string, error) {
	if m.exeErr != nil || m.exePath == "" {
		return "", fmt.Errorf("无法定位当前可执行文件路径: %v", m.exeErr)
	}
	if m.status.DevBinary {
		return "", fmt.Errorf("当前为 go run 开发模式，无法自更新；请运行编译后的单文件二进制")
	}
	if asset == nil {
		st, err := m.Check()
		if err != nil {
			return "", err
		}
		if !st.UpdateAvailable {
			return "已是最新版本 " + m.version, nil
		}
		rel, err := m.fetchLatest()
		if err != nil {
			return "", err
		}
		asset, err = SelectAsset(rel.Assets, runtime.GOOS, runtime.GOARCH, os.Getenv("GOARM"))
		if err != nil {
			return "", err
		}
	}
	if asset.BrowserDownloadURL == "" {
		return "", fmt.Errorf("产物 %s 缺少下载地址", asset.Name)
	}
	// 校验下载来源必须是 GitHub 或用户显式配置的镜像，避免被 Release 内容诱导下载任意地址
	if !allowedDownloadHost(asset.BrowserDownloadURL, m.cfg.APIBase) {
		return "", fmt.Errorf("拒绝非 GitHub 下载源: %s", asset.BrowserDownloadURL)
	}

	tmp := m.exePath + ".update"
	defer func() { _ = os.Remove(tmp) }()
	sum, err := m.download(asset, tmp)
	if err != nil {
		return "", err
	}
	if err := m.verifyChecksum(asset, sum); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	bak := m.exePath + ".bak"
	_ = os.Remove(bak)
	if err := os.Rename(m.exePath, bak); err != nil {
		return "", fmt.Errorf("备份当前程序失败: %w", err)
	}
	if err := os.Rename(tmp, m.exePath); err != nil {
		// 回滚备份
		_ = os.Rename(bak, m.exePath)
		return "", fmt.Errorf("替换新版本失败（已回滚）: %w", err)
	}
	ver := m.status.LatestVersion
	if ver == "" {
		ver = strings.TrimPrefix(asset.Name, "gatewayhub-")
	}
	m.mu.Lock()
	m.status.InstalledVersion = ver
	m.status.RestartPending = true
	m.status.UpdateAvailable = false
	m.mu.Unlock()
	log.Printf("[updater] 已安装新版本 %s（备份：%s），等待重启生效", ver, bak)
	return fmt.Sprintf("已下载并安装 %s（备份 %s），请重启以生效", asset.Name, bak), nil
}

func (m *Manager) download(asset *Asset, dst string) (string, error) {
	dlClient := &http.Client{Timeout: 10 * time.Minute}
	resp, err := dlClient.Get(asset.BrowserDownloadURL)
	if err != nil {
		return "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var w io.Writer = io.MultiWriter(f, h)
	if asset.Size > 0 {
		w = io.MultiWriter(f, h, &limitWriter{remaining: asset.Size})
	}
	_, err = io.Copy(w, resp.Body)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if asset.Size > 0 {
		if info, serr := os.Stat(dst); serr == nil && info.Size() != asset.Size {
			return "", fmt.Errorf("下载大小不符：期望 %d，实际 %d", asset.Size, info.Size())
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type limitWriter struct{ remaining int64 }

func (l *limitWriter) Write(p []byte) (int, error) {
	l.remaining -= int64(len(p))
	if l.remaining < 0 {
		return 0, fmt.Errorf("下载内容超出 Release 声明大小")
	}
	return len(p), nil
}

func (m *Manager) verifyChecksum(asset *Asset, sum string) error {
	want := ""
	if asset.Digest != "" {
		parts := strings.SplitN(asset.Digest, ":", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "sha256") {
			want = strings.TrimSpace(parts[1])
		}
	}
	if want == "" {
		// 尝试从 Release 的 checksums.txt / SHA256SUMS 获取
		rel, err := m.fetchLatest()
		if err == nil {
			for _, a := range rel.Assets {
				n := strings.ToLower(a.Name)
				if n == "checksums.txt" || n == "sha256sums" || n == "sha256sums.txt" {
					if text, ferr := m.fetchText(a.BrowserDownloadURL); ferr == nil {
						want = parseChecksumLine(text, asset.Name)
					}
					break
				}
			}
		}
	}
	if want == "" {
		if m.cfg.RequireSHA256 {
			return fmt.Errorf("Release 未提供 %s 的 sha256 校验值，已拒绝安装", asset.Name)
		}
		log.Printf("[updater] 警告：Release 未提供 %s 的 sha256，跳过校验", asset.Name)
		return nil
	}
	if !strings.EqualFold(want, sum) {
		return fmt.Errorf("SHA256 校验失败：期望 %s，实际 %s", want, sum)
	}
	return nil
}

func (m *Manager) fetchText(url string) (string, error) {
	if !allowedDownloadHost(url, m.cfg.APIBase) {
		return "", fmt.Errorf("非法校验文件地址")
	}
	resp, err := m.client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(b), err
}

func parseChecksumLine(text, assetName string) string {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			name := strings.TrimPrefix(fields[1], "*")
			if name == assetName || filepath.Base(name) == assetName {
				return fields[0]
			}
		}
	}
	return ""
}

// Rollback 用 .bak 恢复上一版本
func (m *Manager) Rollback() error {
	if m.exeErr != nil {
		return m.exeErr
	}
	bak := m.exePath + ".bak"
	if _, err := os.Stat(bak); err != nil {
		return fmt.Errorf("未找到备份文件 %s", bak)
	}
	broken := m.exePath + ".broken"
	_ = os.Remove(broken)
	if err := os.Rename(m.exePath, broken); err != nil {
		return err
	}
	if err := os.Rename(bak, m.exePath); err != nil {
		_ = os.Rename(broken, m.exePath)
		return err
	}
	m.mu.Lock()
	m.status.RestartPending = true
	m.status.InstalledVersion = ""
	m.mu.Unlock()
	return nil
}

// Restart 拉起新进程；Unix 下由调用方直接 syscall.Exec，Windows 下启动子进程后退出当前进程。
func (m *Manager) Restart() error {
	if runtime.GOOS != "windows" {
		return syscallExec(m.exePath, os.Args)
	}
	cmd := exec.Command(m.exePath, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Start(); err != nil {
		return err
	}
	return nil
}

// MarkRestartFailed 记录重启失败原因
func (m *Manager) MarkRestartFailed(err error) {
	m.mu.Lock()
	m.status.LastError = "重启失败: " + err.Error()
	m.mu.Unlock()
	log.Printf("[updater] 重启失败: %v", err)
}

// RestartAndExit 等待响应刷出后拉起新进程并退出（供 Web 管理端调用）
func (m *Manager) RestartAndExit() {
	if err := m.Restart(); err != nil {
		m.MarkRestartFailed(err)
		return
	}
	time.Sleep(300 * time.Millisecond)
	os.Exit(0)
}

// StartAuto 启动后台周期检查（发现新版本且 AutoUpdate=true 时自动安装并回调重启）
func (m *Manager) StartAuto() {
	if !m.cfg.Enabled {
		return
	}
	go func() {
		if m.cfg.AutoCheck {
			time.Sleep(15 * time.Second)
			m.autoOnce()
		}
		tk := time.NewTicker(time.Duration(m.cfg.IntervalHours) * time.Hour)
		defer tk.Stop()
		for {
			select {
			case <-m.stop:
				return
			case <-tk.C:
				m.autoOnce()
			}
		}
	}()
}

func (m *Manager) autoOnce() {
	st, err := m.Check()
	if err != nil || st == nil || !st.UpdateAvailable || st.DevBinary || !m.cfg.AutoUpdate {
		return
	}
	if _, err := m.Install(nil); err != nil {
		log.Printf("[updater] 自动更新失败: %v", err)
		return
	}
	if m.onUpdate != nil {
		m.onUpdate()
	}
}

// Stop 停止后台检查
func (m *Manager) Stop() {
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
}

// CompareVersions 比较语义化版本号（忽略前导 v 与 -beta 等后缀），a>b 返回 1，相等 0，小于 -1
func CompareVersions(a, b string) int {
	pa := versionParts(a)
	pb := versionParts(b)
	max := len(pa)
	if len(pb) > max {
		max = len(pb)
	}
	for i := 0; i < max; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va > vb {
			return 1
		}
		if va < vb {
			return -1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	out := make([]int, 0, 3)
	for _, seg := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(strings.TrimSpace(seg))
		out = append(out, n)
	}
	return out
}

// SelectAsset 按当前平台从 Release 附件中选择对应的单文件二进制
func SelectAsset(assets []Asset, goos, goarch, goarm string) (*Asset, error) {
	want := expectedAssetName(goos, goarch, goarm)
	for i := range assets {
		if strings.EqualFold(assets[i].Name, want) {
			return &assets[i], nil
		}
	}
	// 宽松匹配：同 OS + arch 别名
	archAliases := map[string][]string{
		"amd64": {"x64", "amd64"},
		"386":   {"x32", "386"},
		"arm64": {"arm64"},
		"arm":   {"arm32", "armv6", "arm"},
	}
	for i := range assets {
		name := strings.ToLower(assets[i].Name)
		if !strings.Contains(name, goos) {
			continue
		}
		for _, alias := range archAliases[goarch] {
			if strings.Contains(name, alias) && (goos != "windows" || strings.HasSuffix(name, ".exe")) {
				return &assets[i], nil
			}
		}
	}
	return nil, fmt.Errorf("Release 中没有适配 %s/%s 的产物（期望 %s）", goos, goarch, want)
}

func expectedAssetName(goos, goarch, goarm string) string {
	arch := goarch
	switch {
	case goarch == "amd64":
		arch = "x64"
	case goarch == "386":
		arch = "x32"
	case goarch == "arm" && goarm == "6":
		arch = "armv6"
	case goarch == "arm":
		arch = "arm32"
	}
	osPart := goos
	switch goos {
	case "darwin":
		osPart = "mac"
	case "windows":
		osPart = "win"
	}
	name := fmt.Sprintf("gatewayhub-%s-%s", osPart, arch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func allowedDownloadHost(rawURL, apiBase string) bool {
	if strings.HasPrefix(rawURL, "https://github.com/") ||
		strings.HasPrefix(rawURL, "https://objects.githubusercontent.com/") ||
		strings.HasPrefix(rawURL, "https://release-assets.githubusercontent.com/") {
		return true
	}
	if apiBase != "" && strings.HasPrefix(rawURL, strings.TrimRight(apiBase, "/")+"/") {
		return true
	}
	return false
}

func isDevBinary(exe string) bool {
	return strings.Contains(exe, "go-build") || strings.Contains(exe, "go-build"+string(filepath.Separator))
}

func trimNotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 2000 {
		return s[:2000] + "…"
	}
	return s
}
