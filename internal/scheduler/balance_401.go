package scheduler

// 余额探测 401 的「登录态求证」（借鉴 fork Albert-PZY 9f264ca + c6a3900 / issue #215）：
// 余额刷新是池内唯一的分钟级健康观测量，但拿到错误此前只写一行日志、不碰池状态——
// 上游批量注销会话后，号在 billing/chat 两侧都已 401，面板仍显示「可用」，要等每日
// 22:00 的保活连败满阈（≈3 天）才转 disabled，运维期间看不到任何信号。
//
// 不能把 401 直接当 session dead 计罚：401 有两种成因，
//  1. 会话被上游注销（refresh 回 12153）→ 需重登，应计罚；
//  2. 降级 token（issue #215 评论实测：billing 恒 401、chat 仍可用）→ 号还能干活，计罚会误杀。
// 用 refresh 做一次权威求证即可分开。非 401 不参与：5xx/限流/传输层各有既有惩罚路径。

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logfmt"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

func (s *Scheduler) noteBalanceAuthFailure(a *auth.Auth, uid string, probeErr error) {
	var ue *upstream.Error
	if !errors.As(probeErr, &ue) || ue.Status != http.StatusUnauthorized {
		return
	}
	// 没有 RT 无从求证（静态 key / 企业号等形态）：保持「只记日志」的旧语义。
	if a.RefreshTokenValue() == "" {
		return
	}
	label := logfmt.Label(uid, a.Nickname)
	// 退避只记「refresh 成功」：真死号每轮 refresh 都回 12153 且不轮换 RT，必须每轮都
	// 试，连续计数才能按预期在阈值内判死；把失败也记进退避会让死号永远停在 1/阈。
	if !s.allowAuthHeal(uid) {
		logx.Infof("balance %s: 401（%s 内已求证过登录态，本轮跳过 refresh）", label, authHealBackoff)
		return
	}
	rerr := s.cfg.Upstream.RefreshToken(a, "balance")
	if rerr == nil {
		// 刻意偏离上游（上游此处为 SaveAtomic）：与 chat / keepalive / signin 三处
		// 统一走 SaveAtomicRetry——本路径同样是「上游已轮换 RT，本地必须落盘」，
		// 落盘抖动一次就会丢新 RT，账号下次仍需重登，与补丁二防的是同一类事故。
		if serr := a.SaveAtomicRetry(); serr != nil {
			logx.Warnf("balance %s: 401 后刷新成功但落盘失败: %v", label, serr)
		}
		s.noteAuthHeal(uid)
		s.cfg.Pool.ClearSessionDead(uid)
		logx.Infof("balance %s: 401 经 refresh 求证为降级 token（会话仍活），已换新 token 并清 session dead 计数", label)
		return
	}
	var re *upstream.Error
	// Kind 之外再看一次 code=12153：doJSON 只用 env.Msg 做分类，而上游的 12153 文案
	// 不总是英文原文（本地化后不含 marker 就会落成 ErrClient，死号便永远不计罚）。
	if errors.As(rerr, &re) && (re.Kind == upstream.ErrSessionDead || strings.Contains(re.Msg, "12153")) {
		// 判死前先打「不可续期」标记：AT 若还没过期，这个号仍能接流量，只是救不回来。
		// 必须先标再判禁用——连续 3 次才禁用，中间这几轮正是运维最需要知道的窗口
		// （参照上游 issue #296：上游先让 RT 失效，AT 靠验签多撑一段时间）。
		s.cfg.Pool.MarkRenewDead(uid, a.AccessTokenExpiresAt())
		if s.cfg.Pool.NoteSessionDead(uid) {
			logx.Errorf("balance %s: 连续 %d 次 401 且 refresh 判死 — 禁用（需重新登录）", label, pool.SessionDeadThreshold())
			return
		}
		if st, ok := s.cfg.Pool.Status(uid); ok {
			logx.Warnf("balance %s: 401 且 refresh 判死（session dead 计数 %d/%d）", label, st.SessionDeadFails, pool.SessionDeadThreshold())
		}
		return
	}
	logx.Warnf("balance %s: 401 但 refresh 失败（非 session dead，不计罚）: %v", label, rerr)
}

// authHealBackoff 同一账号 401→refresh 求证的最小间隔。降级 token 每轮探测都会 401，
// 若每轮都刷新，一天会轮换 288 次 RT。
const authHealBackoff = 30 * time.Minute

// allowAuthHeal 退避窗口判定。
func (s *Scheduler) allowAuthHeal(uid string) bool {
	s.authHealMu.Lock()
	defer s.authHealMu.Unlock()
	if t, ok := s.authHealAt[uid]; ok && time.Since(t) < authHealBackoff {
		return false
	}
	return true
}

// noteAuthHeal 记录一次「refresh 成功」的求证时刻。
func (s *Scheduler) noteAuthHeal(uid string) {
	s.authHealMu.Lock()
	defer s.authHealMu.Unlock()
	if s.authHealAt == nil {
		s.authHealAt = make(map[string]time.Time)
	}
	s.authHealAt[uid] = time.Now()
}
