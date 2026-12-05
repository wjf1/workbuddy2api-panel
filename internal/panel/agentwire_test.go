package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestIsLoopbackReq 是写入能力的唯一门禁，必须钉死：
// 只有本机回环请求能改写 agent 配置文件。
func TestIsLoopbackReq(t *testing.T) {
	cases := []struct {
		remote string
		want   bool
	}{
		{"127.0.0.1:1234", true},
		{"[::1]:1234", true},
		{"127.0.0.5:80", true}, // 127.0.0.0/8 整段都是回环
		{"192.168.1.10:5000", false},
		{"10.0.0.3:80", false},
		{"203.0.113.9:443", false},
		{"", false},
		{"garbage", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/panel/api/agents/apply", nil)
		r.RemoteAddr = c.remote
		if got := isLoopbackReq(r); got != c.want {
			t.Errorf("RemoteAddr=%q isLoopback=%v want %v", c.remote, got, c.want)
		}
	}
}

// TestAgentWireApplyRefusesRemote 远程请求必须 403 且带 reason，
// 前端据此降级为片段复制。
func TestAgentWireApplyRefusesRemote(t *testing.T) {
	p := newAgentWirePanel(t)
	body := `{"agent":"codex","model":"cn:glm-5.2"}`
	for _, path := range []string{"/panel/api/agents/preview", "/panel/api/agents/apply"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.RemoteAddr = "192.168.1.10:5000"
		r.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s 远程应 403，实际 %d", path, w.Code)
		}
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s 响应不是 JSON：%v", path, err)
		}
		if resp["reason"] != "non_loopback" {
			t.Errorf("%s 缺少 reason=non_loopback：%v", path, resp)
		}
	}
}

// TestAgentWireApplyRefusesNoKey 未带 Bearer 的本机请求也要被 withAuth 拦住。
func TestAgentWireApplyRefusesNoKey(t *testing.T) {
	p := newAgentWirePanel(t)
	r := httptest.NewRequest(http.MethodPost, "/panel/api/agents/apply",
		strings.NewReader(`{"agent":"codex","model":"cn:glm-5.2"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("无 key 应 401，实际 %d", w.Code)
	}
}

// TestAgentWireSnippetWorksRemotely 片段能力对远程请求可用（第 1 期）。
func TestAgentWireSnippetWorksRemotely(t *testing.T) {
	p := newAgentWirePanel(t)
	for _, agent := range []string{"claude-code", "codex", "zcode", "opencode", "workbuddy"} {
		r := httptest.NewRequest(http.MethodPost, "/panel/api/agents/snippet",
			strings.NewReader(`{"agent":"`+agent+`","model":"cn:glm-5.2"}`))
		r.RemoteAddr = "203.0.113.9:443"
		r.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("%s 片段应 200，实际 %d：%s", agent, w.Code, w.Body.String())
			continue
		}
		var resp struct {
			OK      bool   `json:"ok"`
			Snippet string `json:"snippet"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s 响应不是 JSON：%v", agent, err)
		}
		if !resp.OK || !strings.Contains(resp.Snippet, "cn:glm-5.2") {
			t.Errorf("%s 片段内容不对：%s", agent, resp.Snippet)
		}
	}
}

// TestAgentWireStatusesReportsCanWrite 状态接口要如实报告写入能力，
// 前端据此决定显示「写入」还是「仅复制」。
func TestAgentWireStatusesReportsCanWrite(t *testing.T) {
	p := newAgentWirePanel(t)
	check := func(remote string, wantWrite bool) {
		r := httptest.NewRequest(http.MethodGet, "/panel/api/agents", nil)
		r.RemoteAddr = remote
		r.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("状态接口应 200，实际 %d", w.Code)
		}
		var resp struct {
			CanWrite bool `json:"can_write"`
			Agents   []struct {
				ID string `json:"id"`
			} `json:"agents"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("响应不是 JSON：%v", err)
		}
		if resp.CanWrite != wantWrite {
			t.Errorf("remote=%s can_write=%v want %v", remote, resp.CanWrite, wantWrite)
		}
		if len(resp.Agents) != 5 {
			t.Errorf("应列出 5 个 agent，实际 %d", len(resp.Agents))
		}
	}
	check("127.0.0.1:1234", true)
	check("192.168.1.10:5000", false)
}

// TestAgentWireRejectsUnknownAgent 未知 agent 与空参数要被拒。
func TestAgentWireRejectsUnknownAgent(t *testing.T) {
	p := newAgentWirePanel(t)
	for _, body := range []string{
		`{"agent":"not-exist","model":"cn:x"}`,
		`{"agent":"codex","model":""}`,
		`{"agent":"","model":"cn:x"}`,
		`not json`,
	} {
		r := httptest.NewRequest(http.MethodPost, "/panel/api/agents/snippet", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body=%q 应 400，实际 %d", body, w.Code)
		}
	}
}

// TestAgentWireBaseURLFollowsRequest 写进 agent 配置的地址必须跟请求走，
// 不能硬编码 127.0.0.1:7863（面板可能挂在域名 / 反代后）。
func TestAgentWireBaseURLFollowsRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/panel/api/agents", nil)
	r.Host = "gateway.example.com:8443"
	if got := agentWireBaseURL(r); got != "http://gateway.example.com:8443" {
		t.Errorf("Host 推导 = %q", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := agentWireBaseURL(r); got != "https://gateway.example.com:8443" {
		t.Errorf("X-Forwarded-Proto 应生效，实际 %q", got)
	}
}

// newAgentWirePanel 造一个最小面板（不需要池 / 上游：agentwire 接口不触网）。
func newAgentWirePanel(t *testing.T) *Panel {
	t.Helper()
	return New(Config{APIKey: "test-key"})
}
