package leakguard

import (
	"strings"
	"testing"
)

// TestScanSecretSig 密钥类泄露必须被识别为最高严重度。
func TestScanSecretSig(t *testing.T) {
	body := []byte(`{"db":"mysql://root:S3cretPwd@10.0.0.5:3306/app"}`)
	r := Scan(body, "application/json")
	if !r.Hit {
		t.Fatal("连接串泄露应命中")
	}
	if r.Worst != KindSecret {
		t.Errorf("应判为密钥凭据，实际 %q", r.Worst)
	}
}

func TestScanStack(t *testing.T) {
	body := []byte("panic: runtime error: invalid memory address\ngoroutine 1 [running]:\nmain.main()")
	r := Scan(body, "text/plain")
	if !r.Hit || r.Worst != KindStack {
		t.Errorf("panic 堆栈应命中: %+v", r)
	}
}

func TestScanInternalAddr(t *testing.T) {
	body := []byte("upstream http://192.168.1.20:8080/api failed")
	r := Scan(body, "text/html")
	if !r.Hit {
		t.Fatal("内网地址应命中")
	}
	found := false
	for _, f := range r.Findings {
		if f.Kind == KindInternal {
			found = true
		}
	}
	if !found {
		t.Errorf("应含内网地址类型: %+v", r.Findings)
	}
}

// TestScanBenign 正常业务内容不得误报（零误报是硬要求）。
func TestScanBenign(t *testing.T) {
	cases := []string{
		`<html><body><h1>星海文学</h1><p>最新章节已更新</p></body></html>`,
		`{"code":0,"data":{"title":"第一章","content":"正文内容……"}}`,
		`用户协议：本服务仅限个人学习使用。`,
	}
	for _, c := range cases {
		if r := Scan([]byte(c), "text/html"); r.Hit {
			t.Errorf("正常内容误报: %q -> %+v", c, r.Findings)
		}
	}
}

// TestScanSkipsBinary 二进制不扫（性能与误判双考虑）。
func TestScanSkipsBinary(t *testing.T) {
	body := []byte("\x89PNG\r\n\x1a\n panic: fake")
	if r := Scan(body, "image/png"); r.Hit {
		t.Error("二进制不应扫描")
	}
}

// TestRedact 日志里的样本必须脱敏，不能把密钥原文写进日志。
func TestRedact(t *testing.T) {
	got := redact("AKIAIOSFODNN7EXAMPLE")
	if strings.Contains(got, "IOSFODNN7EXAMPLE") {
		t.Errorf("未脱敏: %q", got)
	}
	if !strings.Contains(got, "***") {
		t.Errorf("应含掩码: %q", got)
	}
}

func TestBlockPageNoLeak(t *testing.T) {
	page := string(BlockPage(KindSecret))
	if strings.Contains(page, "mysql://") || strings.Contains(page, "PRIVATE") {
		t.Error("阻断页不得包含原始敏感内容")
	}
	if !strings.Contains(page, "已被网关阻断") {
		t.Error("阻断页应说明原因")
	}
}
