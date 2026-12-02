package server

import (
	"testing"
	"time"
)

// TestTTFTBreakdown 钉死 TTFT 三段分解：
// 总 TTFB = ownMs（网关自身）+ retriedMs（轮转等待）+ upstreamMs（末次上游往返）。
func TestTTFTBreakdown(t *testing.T) {
	base := time.Now()
	s := &chatStat{start: base}
	// 模拟：请求进入 → 100ms 后首跳（网关自身耗时）
	s.firstAttemptAt = base.Add(100 * time.Millisecond)
	// 首跳失败，200ms 后第二跳（这 200ms 是上一跳的往返+退避）
	s.lastAttemptAt = base.Add(100 * time.Millisecond)
	second := base.Add(300 * time.Millisecond)
	s.rotateWaiting += second.Sub(s.lastAttemptAt)
	s.lastAttemptAt = second
	// 第二跳成功，再 400ms 后首帧 → TTFB = 700ms
	s.ttfb = 700 * time.Millisecond
	s.attempts = 2

	e := (&requestTrace{start: base, stat: s}).event(200)
	if e.OwnMs != 100 {
		t.Errorf("own_ms 应为 100，得 %d", e.OwnMs)
	}
	if e.RetriedMs != 200 {
		t.Errorf("retried_ms 应为 200，得 %d", e.RetriedMs)
	}
	if e.UpstreamMs != 400 {
		t.Errorf("upstream_ms 应为 400（TTFB 700 - own 100 - retried 200），得 %d", e.UpstreamMs)
	}
	// 三段相加应等于 TTFB（本用例是精确整数，无取整误差）
	if sum := e.OwnMs + e.RetriedMs + e.UpstreamMs; sum != e.TTFBMs {
		t.Errorf("三段之和 %d 应等于 TTFB %d", sum, e.TTFBMs)
	}
}

// TestTTFTNoRotation 钉死：无轮转时 retried_ms 为 0，upstream_ms 吃掉剩余。
func TestTTFTNoRotation(t *testing.T) {
	base := time.Now()
	s := &chatStat{start: base, firstAttemptAt: base.Add(50 * time.Millisecond), ttfb: 250 * time.Millisecond}
	e := (&requestTrace{start: base, stat: s}).event(200)
	if e.RetriedMs != 0 {
		t.Errorf("无轮转时 retried_ms 应为 0，得 %d", e.RetriedMs)
	}
	if e.OwnMs != 50 || e.UpstreamMs != 200 {
		t.Errorf("own=%d upstream=%d，期望 50/200", e.OwnMs, e.UpstreamMs)
	}
}

// TestTTFTNeverNegative 钉死：时钟粒度导致的负值钳零，不产出负数耗时（宁缺勿造）。
func TestTTFTNeverNegative(t *testing.T) {
	base := time.Now()
	// firstAttemptAt 早于 start（人为构造异常）：own 钳零
	s := &chatStat{start: base, firstAttemptAt: base.Add(-50 * time.Millisecond), ttfb: 10 * time.Millisecond}
	e := (&requestTrace{start: base, stat: s}).event(200)
	if e.OwnMs != 0 {
		t.Errorf("own_ms 应钳零，得 %d", e.OwnMs)
	}
	if e.UpstreamMs < 0 {
		t.Errorf("upstream_ms 不应为负，得 %d", e.UpstreamMs)
	}
}

// TestTTFTNoAttempt 钉死：从未打上游（本地直接失败）时不产分解字段。
func TestTTFTNoAttempt(t *testing.T) {
	base := time.Now()
	s := &chatStat{start: base}
	e := (&requestTrace{start: base, stat: s}).event(503)
	if e.OwnMs != 0 || e.RetriedMs != 0 || e.UpstreamMs != 0 {
		t.Errorf("无上游尝试时三个字段都应为 0，得 %d/%d/%d", e.OwnMs, e.RetriedMs, e.UpstreamMs)
	}
}
