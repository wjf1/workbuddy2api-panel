package reqlog

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestEventJSONHasTTFTBreakdown 钉死归档 JSON 契约：三个分解字段以短名落盘，
// 且 omitempty 生效（无轮转时不写 retried_ms，旧读端不受影响）。
func TestEventJSONHasTTFTBreakdown(t *testing.T) {
	e := Event{RequestID: "r1", TTFBMs: 700, OwnMs: 100, RetriedMs: 200, UpstreamMs: 400}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"own_ms":100`, `"retried_ms":200`, `"upstream_ms":400`, `"ttfb_ms":700`} {
		if !strings.Contains(s, want) {
			t.Errorf("归档 JSON 应含 %s，得 %s", want, s)
		}
	}

	// 零值省略：旧行为与体积不变
	e2 := Event{RequestID: "r2"}
	b2, _ := json.Marshal(e2)
	if strings.Contains(string(b2), "own_ms") || strings.Contains(string(b2), "retried_ms") || strings.Contains(string(b2), "upstream_ms") {
		t.Errorf("零值时应 omitempty 省略，得 %s", b2)
	}
}
