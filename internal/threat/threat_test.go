package threat

import (
	"testing"
	"time"
)

// TestJudgeBenign 正常浏览器访问不应被判为威胁（零误报是硬要求）。
func TestJudgeBenign(t *testing.T) {
	tr := NewTracker(0)
	uaStr := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	for _, p := range []string{"/", "/api/articles", "/static/app.js", "/user/profile?id=42"} {
		r := tr.Judge("1.2.3.4", "GET", p, "", uaStr, 200)
		if r.Level != LevelNone {
			t.Errorf("正常请求 %q 被误判: %+v", p, r)
		}
	}
}

// TestJudgeScanPath 高置信扫描路径直接判攻击。
func TestJudgeScanPath(t *testing.T) {
	tr := NewTracker(0)
	r := tr.Judge("5.6.7.8", "GET", "/.env", "", "curl/8.0", 404)
	if r.Level != LevelAttack {
		t.Errorf("/.env 应判攻击，实际 %+v", r)
	}
	if r.Type != "扫描探测" {
		t.Errorf("类型应为扫描探测，实际 %q", r.Type)
	}
}

// TestJudgeTraversal 路径穿越特征 + 注入标记。
func TestJudgeTraversal(t *testing.T) {
	tr := NewTracker(0)
	r := tr.Judge("5.6.7.8", "GET", "/download?file=../../etc/passwd", "file=../../etc/passwd", "curl/8.0", 400)
	if r.Level == LevelNone {
		t.Errorf("穿越应至少判可疑/攻击: %+v", r)
	}
}

// TestScanAggregation 单次可疑只记可疑；同一 IP 多次扫描才升为攻击。
func TestScanAggregation(t *testing.T) {
	tr := NewTracker(0)
	uaStr := "sqlmap/1.7"
	// 第一次：单个注入特征
	first := tr.Judge("9.9.9.9", "GET", "/?q=union select", "q=union select", uaStr, 200)
	if first.Level == LevelAttack {
		t.Logf("首次即判攻击也可接受（多信号叠加）: %+v", first)
	}
	// 连续扫多个高置信路径 → 必然聚合为攻击
	var last Result
	for i := 0; i < 4; i++ {
		last = tr.Judge("9.9.9.9", "GET", "/wp-admin", "", "sqlmap/1.7", 404)
	}
	if last.Level != LevelAttack {
		t.Errorf("连续扫描应判攻击: %+v", last)
	}
}

// TestSweep 过期状态被清理，防内存增长。
func TestSweep(t *testing.T) {
	tr := NewTracker(time.Millisecond)
	tr.Judge("1.1.1.1", "GET", "/.env", "", "curl", 404)
	time.Sleep(5 * time.Millisecond) // 超过 ttl*2 才判定过期
	if n := tr.Sweep(); n != 1 {
		t.Errorf("应清理 1 条，实际 %d", n)
	}
}
