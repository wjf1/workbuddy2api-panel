// update.go 面板的一键更新端点：检查新版本 / 执行更新（验签 + 替换 + 重启）。
//
//	GET  /panel/api/update/check  → {current, latest, newer, tag}（只查不动）
//	POST /panel/api/update/apply  → 完整信任链替换（minisign 验签 → sha256 比对
//	                                → 解压内核验 → .bak 回滚点），响应 200 后
//	                                异步重启进程；失败一律不替换并回具体原因。
//
// 仓库坐标与公钥由 Config.UpdateRepo / Config.UpdatePubKey 注入（构建期
// main.go 从 appVersion 常量与 -X 编译变量装配；空公钥 = 拒绝自动更新）。
package panel

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/updater"
)

// updateState 面板级更新互斥：同一时间只允许一个更新流程在跑（双击/多标签
// 并发触发时第二次 409，与 autotask 的 taskLocks 同哲学）。
var updateMu sync.Mutex

// updateCheck 只读检查最新版本（不触发下载与替换）。
func (p *Panel) updateCheck(w http.ResponseWriter, r *http.Request) {
	owner, repo := splitRepo(p.cfg.UpdateRepo)
	if owner == "" {
		writeErr(w, http.StatusServiceUnavailable, "未配置更新仓库（UpdateRepo）")
		return
	}
	cur := stripPanelSuffix(p.cfg.Version)
	info, err := updater.LatestRelease(owner, repo, cur)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "查询最新版本失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "current": p.cfg.Version, "tag": info.Tag,
		"latest": info.Version, "newer": info.Newer,
		"signed": p.cfg.UpdatePubKey != "",
	})
}

// updateApply 执行完整更新。响应在替换成功后立即返回（重启由 goroutine 延后
// 执行，客户端拿到的仍是旧进程写的 200）。
func (p *Panel) updateApply(w http.ResponseWriter, r *http.Request) {
	if !updateMu.TryLock() {
		writeErr(w, http.StatusConflict, "已有更新流程在进行中")
		return
	}
	defer updateMu.Unlock()

	owner, repo := splitRepo(p.cfg.UpdateRepo)
	if owner == "" {
		writeErr(w, http.StatusServiceUnavailable, "未配置更新仓库（UpdateRepo）")
		return
	}
	cur := stripPanelSuffix(p.cfg.Version)
	info, err := updater.LatestRelease(owner, repo, cur)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "查询最新版本失败: "+err.Error())
		return
	}
	if !info.Newer {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": false,
			"message": "已是最新版本（" + p.cfg.Version + "）"})
		return
	}
	exePath, err := os.Executable()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "定位可执行文件失败: "+err.Error())
		return
	}
	logx.Warnf("panel: 开始自动更新 %s → %s（exe=%s）", cur, info.Tag, exePath)
	res, err := updater.Apply(info, p.cfg.UpdatePubKey, exePath)
	if err != nil {
		logx.Warnf("panel: 自动更新失败: %v", err)
		writeErr(w, http.StatusBadGateway, "更新失败（未替换，原版本继续运行）: "+err.Error())
		return
	}
	logx.Warnf("panel: 更新替换完成 %s → %s（%d 字节，备份 %s），1500ms 后重启",
		res.FromVersion, res.ToTag, res.Bytes, res.BackupPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "updated": true, "from": res.FromVersion, "to": res.ToTag,
		"bytes": res.Bytes, "backup": res.BackupPath,
		"message": "替换完成，服务将在约 2 秒后自动重启（旧版备份在 .bak）",
	})
	// 响应先落地，再异步重启（RestartSelf 内部已带 1500ms 延迟）。
	go func() {
		time.Sleep(200 * time.Millisecond) // 等 writeJSON 的缓冲 flush 出网
		if err := updater.RestartSelf(exePath); err != nil {
			logx.Warnf("panel: 自动重启拉起失败（计划任务崩溃重启将兜底）: %v", err)
		}
	}()
}

// splitRepo "owner/repo" 拆分；空/非法 → ("", "")。
func splitRepo(s string) (string, string) {
	owner, repo, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok || owner == "" || repo == "" {
		return "", ""
	}
	return owner, repo
}

// stripPanelSuffix appVersion "1.24.0-panel" → "1.24.0"（与 updater 的纯数值
// semver 比较对齐；无后缀时原样返回）。
func stripPanelSuffix(v string) string {
	if i := strings.Index(v, "-"); i > 0 {
		return v[:i]
	}
	return v
}
