// agentwire.go 面板的「一键接入 agent」接口：把网关模型目录接到本机 AI agent。
//
// 两档能力，对应两个安全等级：
//
//	片段（snippet）  —— 任何访问方式都可用。纯文本，前端复制或下载脚本。
//	写入（apply）    —— **仅本机回环请求**可用。直接改写 agent 自己的配置文件。
//
// 为什么写入要卡回环：面板能读写本机 agent 的配置文件（含 api_key 明文），
// 这是一个全新的能力面。网关常被绑在 0.0.0.0 / docker 端口映射上暴露给局域网，
// 若允许远程请求写入，等于把「改本机 Claude Code / Codex 配置」的权限开放给任何
// 拿到面板 key 的人——即使有 Bearer 鉴权，key 也可能经日志、截图、浏览器
// localStorage 泄露。回环判定把能力面收敛到「本人在本机操作」这一种情形，
// 与 insecure_write_guard「回环自用零配置」的既有语义一致。
//
// 远程访问时接口返回 403 且带 reason，前端据此降级为片段复制并说明原因。
package panel

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/linguo2625469/workbuddy2api-panel/internal/agentwire"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
)

// agentWireInput 是前端提交的接线请求。
type agentWireInput struct {
	Agent  string            `json:"agent"`
	Model  string            `json:"model"`
	Effort string            `json:"effort"`
	Models []agentwire.Model `json:"models"`
}

// isLoopbackReq 判断请求是否来自本机回环地址。
// 只看 RemoteAddr（TCP 连接的远端），不看 X-Forwarded-For——后者可被客户端伪造，
// 拿它当授权依据等于把门禁降级成无。
func isLoopbackReq(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// agentWireStatuses 返回各 agent 的安装状态与可还原备份数。
// 只读，任何访问方式都可用（不含密钥）。
func (p *Panel) agentWireStatuses(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"agents":      agentwire.Statuses(),
		"can_write":   isLoopbackReq(r),
		"base_url":    agentWireBaseURL(r),
		"has_api_key": strings.TrimSpace(p.apiKey()) != "",
	})
}

// agentWireSnippet 返回给定 agent 的配置片段（第 1 期能力）。
// 片段里含网关 api_key 明文，因此必须过 withAuth（与其它面板接口同一口径）。
func (p *Panel) agentWireSnippet(w http.ResponseWriter, r *http.Request) {
	in, ok := p.agentWireInput(w, r)
	if !ok {
		return
	}
	a, found := agentwire.Lookup(in.Agent)
	if !found {
		writeErr(w, http.StatusBadRequest, "未知的 agent："+in.Agent)
		return
	}
	aw := agentwire.Input{
		BaseURL: agentWireBaseURL(r),
		APIKey:  p.apiKey(),
		Model:   in.Model,
		Models:  in.Models,
		Effort:  in.Effort,
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"agent":   a.ID,
		"name":    a.Name,
		"snippet": a.Snippet(aw),
	})
}

// agentWirePreview 返回改动预览（diff），不落盘。仅本机可用。
func (p *Panel) agentWirePreview(w http.ResponseWriter, r *http.Request) {
	in, ok := p.agentWireInput(w, r)
	if !ok {
		return
	}
	if !isLoopbackReq(r) {
		writeAgentWireDenied(w)
		return
	}
	plan, err := agentwire.BuildPlan(in.Agent, agentwire.Input{
		BaseURL: agentWireBaseURL(r),
		APIKey:  p.apiKey(),
		Model:   in.Model,
		Models:  in.Models,
		Effort:  in.Effort,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plan": plan})
}

// agentWireApply 写入 agent 配置。仅本机可用。
func (p *Panel) agentWireApply(w http.ResponseWriter, r *http.Request) {
	in, ok := p.agentWireInput(w, r)
	if !ok {
		return
	}
	if !isLoopbackReq(r) {
		writeAgentWireDenied(w)
		return
	}
	plan, err := agentwire.Apply(in.Agent, agentwire.Input{
		BaseURL: agentWireBaseURL(r),
		APIKey:  p.apiKey(),
		Model:   in.Model,
		Models:  in.Models,
		Effort:  in.Effort,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	logx.Infof("panel: 一键接入已写入 agent=%s model=%s（%d 个文件）", in.Agent, in.Model, len(plan.Files))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plan": plan})
}

// agentWireBackups 列出可还原备份。只读，但暴露本机路径，仅本机可用。
func (p *Panel) agentWireBackups(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackReq(r) {
		writeAgentWireDenied(w)
		return
	}
	id := r.URL.Query().Get("agent")
	list, err := agentwire.ListBackups(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backups": list})
}

// agentWireRestore 从备份还原。仅本机可用。
func (p *Panel) agentWireRestore(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackReq(r) {
		writeAgentWireDenied(w)
		return
	}
	var body struct {
		Agent  string `json:"agent"`
		Backup string `json:"backup"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := agentwire.Restore(body.Agent, body.Backup); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// writeAgentWireDenied 拒绝远程写入请求，并说明原因供前端降级。
func writeAgentWireDenied(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok":     false,
		"error":  "写入本机 agent 配置仅允许本机（回环地址）访问；远程访问请使用「复制配置片段」",
		"reason": "non_loopback",
	})
}

// agentWireInput 解析并校验请求体。
func (p *Panel) agentWireInput(w http.ResponseWriter, r *http.Request) (agentWireInput, bool) {
	var in agentWireInput
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取请求体失败")
		return in, false
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return in, false
	}
	in.Agent = strings.TrimSpace(in.Agent)
	in.Model = strings.TrimSpace(in.Model)
	in.Effort = strings.TrimSpace(in.Effort)
	if in.Agent == "" || in.Model == "" {
		writeErr(w, http.StatusBadRequest, "agent 与 model 均不能为空")
		return in, false
	}
	return in, true
}

// agentWireBaseURL 从请求推导网关对外地址（scheme + host）。
// 用 Host 头而不是硬编码 127.0.0.1:7863：用户可能把面板挂在域名 / 反代 / 其它端口后，
// 写进 agent 配置的地址必须是 agent 实际能访问到的那个。
func agentWireBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto == "http" || proto == "https" {
		scheme = proto
	}
	host := r.Host
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	if host == "" {
		host = "127.0.0.1:7863"
	}
	return scheme + "://" + host
}
