package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gatewayhub/internal/config"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.7.40", "1.7.40", 0},
		{"v1.7.41", "1.7.40", 1},
		{"1.7.9", "1.7.40", -1},
		{"v2.0.0", "1.99.99", 1},
		{"1.8.0-beta.1", "1.7.40", 1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	assets := []Asset{
		{Name: "gatewayhub-win-x64.exe"},
		{Name: "gatewayhub-linux-x64"},
		{Name: "gatewayhub-linux-arm64"},
		{Name: "gatewayhub-mac-arm64"},
	}
	cases := []struct {
		goos, goarch, want string
	}{
		{"windows", "amd64", "gatewayhub-win-x64.exe"},
		{"linux", "amd64", "gatewayhub-linux-x64"},
		{"linux", "arm64", "gatewayhub-linux-arm64"},
		{"darwin", "arm64", "gatewayhub-mac-arm64"},
	}
	for _, c := range cases {
		a, err := SelectAsset(assets, c.goos, c.goarch, "")
		if err != nil || a.Name != c.want {
			t.Errorf("SelectAsset(%s,%s)=%v,%v want %s", c.goos, c.goarch, a, err, c.want)
		}
	}
	if _, err := SelectAsset(assets, "plan9", "mips", ""); err == nil {
		t.Error("expected error for unsupported platform")
	}
}

func TestCheckAndInstall(t *testing.T) {
	newBinary := []byte("NEW-VERSION-BINARY-CONTENT")
	sum := sha256.Sum256(newBinary)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	assetName := expectedAssetName(runtime.GOOS, runtime.GOARCH, "")

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/HerryABU/gatewayhub/releases/latest":
			rel := Release{
				TagName: "v9.9.9",
				Name:    "GatewayHub 9.9.9",
				Body:    "## 更新\n- 测试自动更新",
				HTMLURL: "https://github.com/HerryABU/gatewayhub/releases/tag/v9.9.9",
				Assets:  []Asset{{Name: assetName, BrowserDownloadURL: srv.URL + "/download/" + assetName, Digest: digest, Size: int64(len(newBinary))}},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/download/" + assetName:
			_, _ = w.Write(newBinary)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 模拟已安装的二进制文件
	dir := t.TempDir()
	exe := filepath.Join(dir, "gatewayhub-test")
	if err := os.WriteFile(exe, []byte("OLD-VERSION-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(config.UpdaterConfig{
		Enabled: true, Repo: "HerryABU/gatewayhub", APIBase: srv.URL, RequireSHA256: true,
	}, "1.7.40")
	m.exePath = exe
	m.status.DevBinary = false

	st, err := m.Check()
	if err != nil {
		t.Fatal(err)
	}
	if !st.UpdateAvailable || st.LatestVersion != "9.9.9" || st.AssetName != assetName {
		t.Fatalf("unexpected status: %+v", st)
	}
	msg, err := m.Install(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, assetName) {
		t.Fatalf("unexpected install msg: %s", msg)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != string(newBinary) {
		t.Fatalf("new binary not installed: %q err=%v", got, err)
	}
	bak, err := os.ReadFile(exe + ".bak")
	if err != nil || string(bak) != "OLD-VERSION-BINARY" {
		t.Fatalf("backup missing: %q err=%v", bak, err)
	}
	if err := m.Rollback(); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(exe)
	if err != nil || string(restored) != "OLD-VERSION-BINARY" {
		t.Fatalf("rollback failed: %q err=%v", restored, err)
	}
}

func TestChecksumMismatchRejected(t *testing.T) {
	payload := []byte("TAMPERED-BINARY")
	assetName := expectedAssetName(runtime.GOOS, runtime.GOARCH, "")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/") {
			_ = json.NewEncoder(w).Encode(Release{TagName: "v9.9.9", Assets: []Asset{{
				Name: assetName, BrowserDownloadURL: srv.URL + "/dl",
				Digest: "sha256:" + strings.Repeat("0", 64), Size: int64(len(payload)),
			}}})
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	dir := t.TempDir()
	exe := filepath.Join(dir, "gatewayhub-test")
	_ = os.WriteFile(exe, []byte("OLD"), 0o755)
	m := New(config.UpdaterConfig{Repo: "HerryABU/gatewayhub", APIBase: srv.URL, RequireSHA256: true}, "1.7.40")
	m.exePath = exe
	m.status.DevBinary = false
	if _, err := m.Install(nil); err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "OLD" {
		t.Fatal("binary modified despite checksum failure")
	}
}
