// 持久化：本地 state.json 落盘/加载、Redis 快照镜像（StoreSnapshotter）、
// 后台 flusher、择新恢复（RestoreFromSnapshot）。
package pool

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/safefile"
)

var flushInterval = 5 * time.Second

// persistLogEvery 连续落盘失败每 N 次打一条提醒（flusher 5s 一把 ≈ 1 分钟一次），
// 避免磁盘持续满/权限丢失时日志刷屏。
const persistLogEvery = 12

// snapshot 池状态快照（Redis 镜像用）。与本地 state.json 同源（stateFile），
// 额外带 savedAt 时间戳供"择新恢复"（比较本地与 Redis 快照的新旧）。
type snapshot struct {
	stateFile
	SavedAt time.Time `json:"saved_at"`
}

// Pool 账号池。
type StoreSnapshotter interface {
	SaveState(data []byte)
	LoadState() ([]byte, bool)
}

// RestoreFromSnapshot 择新恢复：比较本地 state.json 与 Redis 快照，采用较新者。
//
// 判据按可靠性排序，先命中先返回：
//  1. **revision（落盘序号）**：两侧均 >0 且不等 → 取大者。序号在同一逻辑状态上单调递增，
//     不受 mtime 被无关操作改写（备份还原、拷贝、杀软扫描）与时钟漂移影响。
//  2. **revision 相等且 >0** → 取本地。同一序号意味着同一次落盘，两侧内容必然一致，
//     此时确定性取本地，不看时钟。
//  3. **回落 mtime / saved_at**：任一侧 revision 为 0（旧版文件）时无序号可比，沿用历史
//     逻辑（快照不早于本地 → 采用快照，否则本地优先）。旧文件的行为与加序号前完全一致。
//
// 本地**不可用**（state.json 缺失或不可读，典型为首次在新卷/新节点启动）时**采用快照**——
// 此时本地根本没有可"优先"的状态，快照是本轮唯一的运行态来源，这正是快照作为「启动恢复
// 备份」的核心场景。分支情形：无快照 / 快照无 savedAt → 本地优先（无判据可比）。
//
// 每种情形都打一条对应的恢复来源日志，便于对账。必须在 SyncToDir 之前调用
// （SyncToDir 只增删不入值：值只能来自本地 load 或本函数采用快照）。
func (p *Pool) RestoreFromSnapshot() {
	store := p.store
	if store == nil || p.stateFp == "" {
		return
	}
	localInfo, localErr := os.Stat(p.stateFp)
	// 本地版本号：读不到或旧文件无该字段 → 0（= 不可比）。
	localRev := int64(0)
	if localErr == nil {
		localRev = localRevision(p.stateFp)
	}
	raw, ok := store.LoadState()
	if !ok {
		if localErr == nil {
			logx.Infof("pool: 恢复来源=本地 state.json（无 Redis 快照）本地 rev=%d", localRev)
		}
		return
	}
	var snap snapshot
	if json.Unmarshal(raw, &snap) != nil || snap.SavedAt.IsZero() {
		// 快照无 savedAt：无法比较新旧，本地优先。
		logx.Infof("pool: 恢复来源=本地 state.json（Redis 快照无 saved_at）本地 rev=%d 快照 rev=%d", localRev, snap.Revision)
		return
	}
	if localErr != nil {
		// 本地不可用 → 采用快照（本地没有可"优先"的状态）。
		//
		// 旧实现把该情形与「本地较新」合并成同一个 fall-through：既不改内存、不置 dirty
		//（有效快照被静默丢弃），又打出"本地 state.json（较新于 Redis 快照 …）"——一次
		// 从未发生过的比较，把排障引向根本不存在的本地文件；随后 SyncToDir 只增删不入值，
		// 全池运行态（credits/冷却/熔断计数/usedSeq/lastUsed）被清零。
		p.adoptSnapshot(snap)
		logx.Infof("pool: 恢复来源=Redis 快照 (saved_at=%s, rev=%d)（本地 state.json 不可用: %v）",
			snap.SavedAt.Format(time.RFC3339), snap.Revision, localErr)
		return
	}
	// —— 判据 1：revision 两侧可比且不等 → 取大者（不碰时钟、不看 mtime）——
	if localRev > 0 && snap.Revision > 0 && localRev != snap.Revision {
		if snap.Revision > localRev {
			p.adoptSnapshot(snap)
			logx.Infof("pool: 恢复来源=Redis 快照 (rev=%d > 本地 rev=%d，按版本号判定；saved_at=%s, mtime=%s)",
				snap.Revision, localRev, snap.SavedAt.Format(time.RFC3339), localInfo.ModTime().Format(time.RFC3339))
			return
		}
		logx.Infof("pool: 恢复来源=本地 state.json（rev=%d > 快照 rev=%d，按版本号判定；mtime=%s, saved_at=%s）",
			localRev, snap.Revision, localInfo.ModTime().Format(time.RFC3339), snap.SavedAt.Format(time.RFC3339))
		return
	}
	// —— 判据 2：revision 相等且 >0 → 同一次落盘，两侧内容必然一致，确定性取本地 ——
	if localRev > 0 && localRev == snap.Revision {
		logx.Infof("pool: 恢复来源=本地 state.json（两侧 rev 相同=%d，同一次落盘，不看时钟；mtime=%s, saved_at=%s）",
			localRev, localInfo.ModTime().Format(time.RFC3339), snap.SavedAt.Format(time.RFC3339))
		return
	}
	// —— 判据 3（回落）：任一侧 revision 为 0（旧版文件），无序号可比，沿用 mtime/saved_at ——
	if !localInfo.ModTime().After(snap.SavedAt) {
		// 快照不早于本地 → 采用快照。
		p.adoptSnapshot(snap)
		logx.Infof("pool: 恢复来源=Redis 快照 (saved_at=%s, rev=%d)（本地 rev=%d 不可比，按 mtime=%s 判定）",
			snap.SavedAt.Format(time.RFC3339), snap.Revision, localRev, localInfo.ModTime().Format(time.RFC3339))
		return
	}
	// 走到这里必然是「本地存在且严格新于快照」，日志结论属实。
	logx.Infof("pool: 恢复来源=本地 state.json（rev=%d, mtime=%s；快照 rev=%d, saved_at=%s；一侧 rev 不可比，按时间判定）",
		localRev, localInfo.ModTime().Format(time.RFC3339), snap.Revision, snap.SavedAt.Format(time.RFC3339))
}

// applySnapshotLocked 用 Redis 快照覆盖内存状态（已在择新判定后采用）。调用方必须已持有 p.mu。
// adoptSnapshot 采用 Redis 快照为当前池状态，并置 dirty 让下一次落盘把它物化回本地
// state.json（否则快照只在内存生效，下次崩溃恢复又回到旧本地文件）。
func (p *Pool) adoptSnapshot(s snapshot) {
	p.mu.Lock()
	p.applySnapshotLocked(s)
	p.mu.Unlock()
	p.dirty.Store(true)
}

func (p *Pool) applySnapshotLocked(s snapshot) {
	p.byUID = map[string]*entry{}
	p.applyAccountsLocked(s.Accounts)
	// 接上快照的版本号：不从 0 重来，否则恢复后的第一次落盘 revision 会"倒退"，
	// 日志里看起来像状态被回滚（实际只是计数器重置）。
	p.revision = s.Revision
}

// startFlusher 周期性把 dirty 状态落盘（5s 一轮，锁外写盘）。
func (p *Pool) startFlusher() {
	stopCh := make(chan struct{})
	// 在启动 goroutine 前同步写入（避免与测试对 flushInterval 的恢复写竞争）；
	// stopCh 同步登记，Close 才能可靠停止（New 与 startFlusher 之间无并发窗口）。
	p.stopCh = stopCh
	interval := flushInterval
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				p.persistState()
				// 余额趋势节流落盘（锁内拷贝、锁外写；节流窗口 5 分钟）。
				p.flushCreditsHistory(false)
			case <-stopCh:
				return
			}
		}
	}()
}

// Flush 同步把内存状态落盘（幂等：无变更不写盘）。供进程退出前调用。
// 锁内只取快照，Marshal + fsync + rename 全在锁外——磁盘被实时扫描/满载拖慢时
// 不阻塞选号与状态查询（「锁内不做 IO」纪律；credithistory 死锁教训的同类修复）。
func (p *Pool) Flush() {
	p.persistState()
}

// persistState 落盘入口（flusher 周期 / Flush / Remove / SyncToDir 共用）：
// 锁内 [dirty 交换 + 快照] → 锁外 [Marshal + safefile 写 + Redis 镜像]。
// 写盘失败把 dirty 复位（下一轮 flusher 自动重试）。
func (p *Pool) persistState() {
	p.mu.Lock()
	if p.stateFp == "" || !p.dirty.Swap(false) {
		p.mu.Unlock()
		return
	}
	p.revision++ // 每次落盘 +1；失败也不回退（序号允许有空洞，但不允许倒退）
	sf := p.stateOverviewLocked()
	sf.Revision = p.revision
	store := p.store
	p.mu.Unlock()

	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		p.notePersistFail(err)
		p.lastPersistErr.Store(err.Error())
		p.dirty.Store(true)
		return
	}
	if dir := filepath.Dir(p.stateFp); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	// safefile：fsync 后 rename（掉电不会留下全 0 的 state.json），并把上一份
	// 有效内容留成 .bak —— 读到坏文件时兜底，冷却/停牌状态不至于一次掉电全丢。
	if err := safefile.WriteKeep(p.stateFp, raw, 0o600); err != nil {
		p.notePersistFail(err)
		p.lastPersistErr.Store(err.Error())
		p.dirty.Store(true) // 失败复位：下一轮 flusher 重试（此前要等下次状态变更）
		return
	}
	p.lastPersistOK.Store(time.Now().Unix())
	p.mu.Lock()
	recovered := p.persistFails > 0
	p.persistFails = 0
	p.mu.Unlock()
	if recovered {
		// 从连续失败中恢复：打一条恢复日志，避免"错误打完却无人知道已恢复"。
		logx.Infof("pool: state.json 落盘恢复（此前连续失败）")
	}
	// 同步镜像一份快照到 Redis（fire-and-forget），与本地 state.json 并存作恢复备份。
	if store != nil {
		snapRaw, err := json.Marshal(snapshot{stateFile: sf, SavedAt: time.Now()})
		if err == nil {
			store.SaveState(snapRaw)
		}
	}
}

// Add 加入账号；已存在则保留原状态、更新凭证（upsert 单账号，不影响其他账号）。
func (p *Pool) load() {
	// safefile.Read：正文坏（掉电留全 0、被截断）时回退 state.json.bak，两边都坏
	// 才放弃。文件不存在是首次启动，保持静默。
	raw, err := safefile.Read(p.stateFp, nil)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logx.Warnf("pool: state.json 不可用（%v），跳过本地状态恢复: %s", err, p.stateFp)
		}
		return
	}
	var sf stateFile
	if json.Unmarshal(raw, &sf) != nil {
		return
	}
	p.applyAccountsLocked(sf.Accounts)
	p.revision = sf.Revision // 从磁盘续上版本号（旧文件无该字段 → 0）
}

// applyAccountsLocked 用持久化账号状态覆盖/插入 byUID（placeholder 凭证，Add 时换全）。
// 本地 load() 与 Redis 快照恢复共用；调用方必须已持有 p.mu。
func (p *Pool) applyAccountsLocked(accounts map[string]stateAccount) {
	now := time.Now()
	for uid, s := range accounts {
		// err_total 优先；旧文件的 err_count（连续错误）作一次性迁移源映射进来（二者取较大者，
		// 尽最大可能保留历史观测信号——旧语义下 err_count 也真实发生过错误，不应丢）。
		errTotal := s.ErrTotal
		if int64(s.ErrCount) > errTotal {
			errTotal = int64(s.ErrCount)
		}
		e := &entry{
			a:                        &auth.Auth{UID: uid}, // placeholder，Add 时会换成完整凭证
			credits:                  s.Credits,
			creditsTotal:             s.CreditsTotal,
			creditsExpiring:          s.CreditsExpiring,
			creditsEarliestExpiry:    s.CreditsEarliestExpiry,
			creditsEarliestRemaining: s.CreditsEarliestRemaining,
			disabled:                 s.Disabled,
			paused:                   s.Paused,
			reason:                   s.Reason,
			until:                    s.Until,
			coolKind:                 s.CoolKind,
			successCount:             s.SuccessCount,
			errTotal:                 errTotal,
			lastErr:                  s.LastErr,
			lastSuccess:              s.LastSuccess,
			lastCheckinDay:           s.LastCheckinDay,
			tokenUsage:               s.TokenUsage,
			softStreak:               s.SoftStreak,
			sessionDeadFails:         s.SessionDeadFails,
			consecutiveFails:         s.ConsecutiveFails,
			renewDead:                s.RenewDead,
			accessExpires:            s.AccessExpires,
			dailyDay:                 s.DailyDay,
			dailyTokens:              s.DailyTokens,
			dailyCreditMilli:         s.DailyCreditMilli,
			modelDailyTokens:         s.ModelDailyTokens,
		}
		// 到期快照按当前时刻惰性清洗：已过期、零剩余或超出总余额的脏数据不恢复。
		if e.creditsExpiring < 0 {
			e.creditsExpiring = 0
		}
		if e.creditsExpiring > e.credits {
			e.creditsExpiring = e.credits
		}
		if e.creditsEarliestRemaining < 0 || e.creditsEarliestRemaining > e.credits {
			e.creditsEarliestRemaining = 0
		}
		if e.creditsEarliestRemaining == 0 || e.creditsEarliestExpiry.IsZero() || !now.Before(e.creditsEarliestExpiry) {
			e.creditsEarliestExpiry = time.Time{}
			e.creditsEarliestRemaining = 0
		}
		// 熔断器持久化恢复：breakerUntil 未过期才恢复（过期不复活），retryCount 仅在
		// 熔断仍有效时保留（否则归零，不保留无用退避指数）。
		if s.BreakerUntil != nil && now.Before(*s.BreakerUntil) {
			e.breakerUntil = *s.BreakerUntil
			e.retryCount = s.RetryCount
		}
		// 不可续期标记惰性清洗：只有「AT 仍未过期」才恢复。AT 已过期时该号已彻底
		// 不可用（renew_dead 的语义就是「靠剩余 AT 寿命撑着」），标记无意义，
		// 应交给禁用/重登路径，不在这里复活一个假的倒计时。
		if e.renewDead && (e.accessExpires.IsZero() || !now.Before(e.accessExpires)) {
			e.renewDead = false
			e.accessExpires = time.Time{}
		}
		// 连败降权：未过期才恢复（过期/零值不写不复活）。
		if s.DegradeUntil != nil && now.Before(*s.DegradeUntil) {
			e.degradeUntil = *s.DegradeUntil
		}
		// 模型级独立冷却（6004 重置墙钟 / 11102 负缓存）：惰性过滤已过期条目。
		if len(s.ModelCooldowns) > 0 {
			for m, mc := range s.ModelCooldowns {
				if mc.Until.IsZero() || !now.Before(mc.Until) {
					continue
				}
				if e.modelCooldowns == nil {
					e.modelCooldowns = map[string]modelCooldown{}
				}
				e.modelCooldowns[m] = modelCooldown{Until: mc.Until, ResetAt: mc.ResetAt, Reason: mc.Reason, AuditOnly: mc.AuditOnly}
			}
		}
		// 成本账本：惰性过滤过期（modelCostTTL 外不恢复）+ 剔除结构破损条目
		// （负 per1k / 零 LastSeen——上游异常或旧文件手改产生的脏数据）。
		if len(s.ModelCosts) > 0 {
			for m, mc := range s.ModelCosts {
				if mc.LastSeen.IsZero() || now.Sub(mc.LastSeen) > modelCostTTL || mc.CostPer1k < 0 {
					continue
				}
				if e.modelCost == nil {
					e.modelCost = map[string]modelCostEntry{}
				}
				e.modelCost[m] = modelCostEntry{CostPer1k: mc.CostPer1k, LastSeen: mc.LastSeen, Samples: mc.Samples}
			}
		}
		p.byUID[uid] = e
	}
}

// notePersistFail 记录一次本地 state.json 落盘失败，并按节流规则决定是否打日志：
// 首败（状态成功→失败）打完整错误、每 persistLogEvery 次连续失败打一条提醒、
// 其余连续失败静默（flusher 5s 一把，磁盘持续满时不刷屏）。
// 恢复成功的日志由 saveLocked 在成功路径统一打。与 redisstore 三处异步写的
// "失败仅打日志、不向上抛"范式对齐，但落盘失败对运维是盲区，故多一层节流（notification）。
func (p *Pool) notePersistFail(err error) {
	if p.persistFails == 0 {
		logx.Errorf("pool: state.json 落盘失败: %v", err)
	} else if p.persistFails%persistLogEvery == 0 {
		logx.Errorf("pool: state.json 连续落盘失败 %d 次: %v", p.persistFails, err)
	}
	p.persistFails++
}

// stateOverviewLocked 收集当前内存状态为 stateFile（供落盘 + 快照镜像复用）。调用方必须已持 p.mu。
func (p *Pool) stateOverviewLocked() stateFile {
	now := time.Now()
	sf := stateFile{Accounts: map[string]stateAccount{}}
	for uid, e := range p.byUID {
		s := stateAccount{
			Credits:                  e.credits,
			CreditsTotal:             e.creditsTotal,
			Disabled:                 e.disabled,
			Paused:                   e.paused,
			Reason:                   e.reason,
			Until:                    e.until,
			CoolKind:                 e.coolKind,
			SuccessCount:             e.successCount,
			ErrTotal:                 e.errTotal,
			LastSuccess:              e.lastSuccess,
			LastErr:                  e.lastErr,
			LastCheckinDay:           e.lastCheckinDay,
			TokenUsage:               e.tokenUsage,
			SoftStreak:               e.softStreak,
			SessionDeadFails:         e.sessionDeadFails,
			ConsecutiveFails:         e.consecutiveFails,
			RenewDead:                e.renewDead,
			AccessExpires:            e.accessExpires,
			DailyDay:                 e.dailyDay,
			DailyTokens:              e.dailyTokens,
			DailyCreditMilli:         e.dailyCreditMilli,
			ModelDailyTokens:         e.modelDailyTokens,
			CreditsExpiring:          e.creditsExpiring,
			CreditsEarliestExpiry:    e.creditsEarliestExpiry,
			CreditsEarliestRemaining: e.creditsEarliestRemaining,
		}
		// 熔断截止：仅未过期才落盘（指针 nil 才能被 omitempty 真省略）。
		if !e.breakerUntil.IsZero() && now.Before(e.breakerUntil) {
			u := e.breakerUntil
			s.BreakerUntil = &u
			s.RetryCount = e.retryCount
		}
		// 连败降权截止：仅未过期才落盘。
		if !e.degradeUntil.IsZero() && now.Before(e.degradeUntil) {
			u := e.degradeUntil
			s.DegradeUntil = &u
		}
		// 模型级独立冷却：惰性过滤已过期条目（Hits 不落盘，重启后 11102 退避从基数重学）。
		if len(e.modelCooldowns) > 0 {
			for m, mc := range e.modelCooldowns {
				if mc.Until.IsZero() || !now.Before(mc.Until) {
					continue
				}
				if s.ModelCooldowns == nil {
					s.ModelCooldowns = map[string]stateModelCooldown{}
				}
				s.ModelCooldowns[m] = stateModelCooldown{Until: mc.Until, ResetAt: mc.ResetAt, Reason: mc.Reason, AuditOnly: mc.AuditOnly}
			}
		}
		// 成本账本：惰性过滤过期观测（modelCostTTL 外不写——陈旧价格不复活）。
		if len(e.modelCost) > 0 {
			for m, mc := range e.modelCost {
				if mc.LastSeen.IsZero() || now.Sub(mc.LastSeen) > modelCostTTL {
					continue
				}
				if s.ModelCosts == nil {
					s.ModelCosts = map[string]stateModelCost{}
				}
				s.ModelCosts[m] = stateModelCost{CostPer1k: mc.CostPer1k, LastSeen: mc.LastSeen, Samples: mc.Samples}
			}
		}
		sf.Accounts[uid] = s
	}
	return sf
}

// localRevision 读本地 state.json 里记录的版本号。仅供恢复日志观测：
// 读不到/解析失败/旧文件无该字段一律返回 0，绝不影响恢复判定。
func localRevision(path string) int64 {
	raw, err := safefile.Read(path, nil)
	if err != nil {
		return 0
	}
	var sf stateFile
	if json.Unmarshal(raw, &sf) != nil {
		return 0
	}
	return sf.Revision
}
