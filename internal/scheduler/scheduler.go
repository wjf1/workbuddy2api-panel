// Package scheduler 定时任务：签到 / 活跃上报 / 猫猫旅行 / token keepalive 四类独立排程。
// 签到成功后重新查余额，余额 > 0 的冷却账号自动解冻。
package scheduler

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/cst"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logfmt"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/session"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// Config 调度器依赖。
//
// 任务开关用「禁用」命名而非「启用」：零值 Config 即四类任务都启用（hours 回落默认），
// 与引入开关前的行为逐字一致（老调用方/老测试无需改动）。
type Config struct {
	Pool           *pool.Pool
	Upstream       *upstream.Client
	CheckinHours   []int // 默认 [9, 21]
	TravelHours    []int // 默认 [9,21]：一趟派出 + 一趟领奖闭环
	ActivityHours  []int // 默认 [10]
	KeepaliveHours []int // 默认 [22]
	BlackcatHours  []int // 默认 [23]：夜猫子（23:00–08:00 计数窗口）
	GrowthHours    []int // 默认 [1]：成长任务队列（Sequential 族每日零点解锁一环，
	// 01:00 自动扫描+执行；避开零点整防解锁竞态）

	// ExpiringSoonWindow 快过期积分窗口：签到/余额刷新查余额时，把到期时间
	// <= now+window 的套餐余额标记为"快过期"（pool 据此做最早到期优先，见
	// entry.creditsEarliestExpiry）。<=0 时不做路由门槛；展示仍使用完整逐包数据。
	ExpiringSoonWindow time.Duration

	// CheckinDisabled 显式关闭签到排程（对应 config 的 schedule.checkin_enabled=false）。
	// 禁用后不再有任何签到时点。旅行不再搭签到便车（已剥离为独立排程）。
	CheckinDisabled bool
	// TravelDisabled 显式关闭猫猫旅行排程（schedule.travel_enabled=false）。
	TravelDisabled bool
	// ActivityDisabled 显式关闭活跃上报排程（schedule.activity_enabled=false）。
	ActivityDisabled bool
	// KeepaliveDisabled 显式关闭 token 保活排程（schedule.keepalive_enabled=false）。
	KeepaliveDisabled bool
	// BlackcatDisabled 显式关闭夜猫子排程（schedule.blackcat_enabled=false）。
	BlackcatDisabled bool
	// GrowthDisabled 显式关闭成长任务自动排程（schedule.growth_enabled=false）。
	GrowthDisabled bool

	// IncludeDisabledInTasks 让「保号类」四任务（签到 / 活跃上报 / token 保活 / 余额刷新）
	// 对已禁用（disabled）的账号也执行（schedule.include_disabled_in_tasks）。
	// 缺省 false = 保持「禁用的跳过」既有语义；打开后禁用号照常签到保号，但**仍不参与
	// 选号**——pool.pick 侧的 disabled 过滤与本开关无关。
	IncludeDisabledInTasks bool

	// GrowthHook 成长任务队列执行回调（panel.RunGrowthQueueOnce：扫描全部账号
	// 待办并执行，与面板「执行全部待办」按钮同管线）。调度器只管时点不管实现——
	// panel 在 scheduler 之后构造，用 SetGrowthHook 事后挂载；nil 时到点跳过。
	GrowthHook func()
	// RecoveredHook 死号复活回调（M8 探活命中；main 注入 → alert webhook）。
	RecoveredHook func(uid, nickname string)

	// RunStampFile 启动补跑去重标记文件路径（空 = 不去重，每次重启都补一轮）。
	// 只记「今天已补跑过哪几类任务」，见 runstamps.go。
	RunStampFile string
}

// Scheduler 调度器。
type Scheduler struct {
	cfg Config

	// mu/adoptTried 领养当日失败记录：uid → 自然日（CST）。门槛未达的账号当日不再重试，
	// 避免同日多趟对上游重试轰炸；进程重启即清零（无需持久化）。
	mu         sync.Mutex
	adoptTried map[string]string

	// schedMu 保护排程参数（时点/开关）；Reconfigure 可在运行期热改（面板保存配置时调用）。
	// rearmSchedule/rearmBalance 是「排程已变，立即重算」通知：Run 与余额刷新循环各自消费，
	// 分别用独立 channel（同 channel 被两个 select 消费会丢信号）。
	schedMu       sync.Mutex
	rearmSchedule chan struct{}
	rearmBalance  chan struct{}

	// balanceInterval 余额刷新间隔（纳秒，0=暂停）。atomic 读写：执行循环每轮读当前值，
	// SetBalanceInterval 可任意时刻热改（面板保存配置）。
	balanceInterval atomic.Int64

	// authHealMu/authHealAt 余额 401 → refresh 求证的退避表（uid → 上次求证时刻），
	// 见 balance_401.go。降级 token 每轮探测都会 401，不去重会一天轮换 288 次 RT。
	authHealMu sync.Mutex
	authHealAt map[string]time.Time

	// M5/M7/M8 运行时可变参数（schedMu 快照；独立 setter 与 SetIncludeDisabledInTasks
	// 同哲学——Reconfigure 已有 12 个位置参数不再追加）：
	//   jitterMinutes 定时任务抖动窗口（分钟，0 = 关闭齐射）；
	//   kaSmart 智能保活（只刷 14d 内到期的号）；
	//   smartDays 智能保活阈值（天）；
	//   probeHours 死号探活时点（空 = 关闭，M8）。
	jitterMinutes int
	kaSmart       bool
	smartDays     int
	probeHours    []int

	// kaMu/kaBackoff 智能保活的失败退避表（uid → 下次重试时刻），M7。
	// 12153 判死不进表（死号重试无意义，走 NoteSessionDead 连续计数）。
	kaMu      sync.Mutex
	kaBackoff map[string]kaBack

	// probeLastRun 死号探活去重（M8）：上次执行的小时键（CST 日|小时）。
	// mu 保护（与 adoptTried 同锁）。
	probeLastRun string

	// stampMu 保护补跑标记文件的读改写（runstamps.go）。与 schedMu 分离：
	// 标记读写会落盘，不能持排程锁做 IO（Reconfigure 会因此阻塞）。
	stampMu sync.Mutex
}

// kaBack 保活失败退避项。
type kaBack struct {
	nextAt time.Time
	tries  int
}

// New 构建。
func New(cfg Config) *Scheduler {
	if len(cfg.CheckinHours) == 0 {
		cfg.CheckinHours = []int{9, 21}
	}
	if len(cfg.TravelHours) == 0 {
		cfg.TravelHours = []int{9, 21}
	}
	if len(cfg.ActivityHours) == 0 {
		cfg.ActivityHours = []int{10}
	}
	if len(cfg.KeepaliveHours) == 0 {
		cfg.KeepaliveHours = []int{22}
	}
	if len(cfg.BlackcatHours) == 0 {
		cfg.BlackcatHours = []int{23}
	}
	return &Scheduler{
		cfg:           cfg,
		adoptTried:    make(map[string]string),
		rearmSchedule: make(chan struct{}, 1),
		rearmBalance:  make(chan struct{}, 1),
		kaBackoff:     make(map[string]kaBack),
	}
}

// ExpiringSoonWindow 返回当前快过期路由窗口（读取时与热配置写在 schedMu 下同步）。
func (s *Scheduler) ExpiringSoonWindow() time.Duration {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	return s.cfg.ExpiringSoonWindow
}

// SetExpiringSoonWindow 热更新快过期路由窗口。窗口变化时清空池内旧快照，避免在下一轮
// 余额刷新覆盖前，继续用旧窗口得出的最早到期顺序选号。
func (s *Scheduler) SetExpiringSoonWindow(d time.Duration) {
	if d < 0 {
		d = 0
	}
	s.schedMu.Lock()
	changed := s.cfg.ExpiringSoonWindow != d
	s.cfg.ExpiringSoonWindow = d
	poolRef := s.cfg.Pool
	s.schedMu.Unlock()
	if changed && poolRef != nil {
		poolRef.ClearExpiringSnapshots()
	}
}

// Reconfigure 热更新排程参数（面板保存配置后调用）：改时点/开关并通知运行中的循环重算。
// 空 hours 视为「未配置」保留原值（与 config.normalize 的回落语义一致）。
// SetGrowthHook 挂载/替换成长任务队列回调（panel 构造晚于 scheduler，事后接线）。
func (s *Scheduler) SetGrowthHook(fn func()) {
	s.schedMu.Lock()
	s.cfg.GrowthHook = fn
	s.schedMu.Unlock()
}

// includeDisabledInTasks 返回保号类任务是否应覆盖禁用账号（配置快照，供循环开头取一次）。
func (s *Scheduler) includeDisabledInTasks() bool {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	return s.cfg.IncludeDisabledInTasks
}

// SetIncludeDisabledInTasks 热更新「保号类任务是否覆盖禁用账号」
// （schedule.include_disabled_in_tasks）。
// 用独立 setter 而非并入 Reconfigure：后者已有 12 个位置参数，继续追加会让调用点难以
// 校对；本开关语义独立（只影响账号过滤，不影响时点），单独设值更清晰。
func (s *Scheduler) SetIncludeDisabledInTasks(v bool) {
	s.schedMu.Lock()
	s.cfg.IncludeDisabledInTasks = v
	s.schedMu.Unlock()
}

// SetJitterMinutes 热更新定时任务抖动窗口（M5；0 = 关闭回到齐射）。
func (s *Scheduler) SetJitterMinutes(v int) {
	if v < 0 {
		v = 0
	}
	s.schedMu.Lock()
	s.jitterMinutes = v
	s.schedMu.Unlock()
}

// SetKeepaliveSmart 热更新智能保活开关与阈值（M7）。smart=true 时定时保活只刷
// ExpiresAt 距今 < days*24h 的账号（RT 恒 60 天滚动，每日全量强刷是 97% 冗余
// 上游调用 + 齐射特征）；手动 RunKeepaliveNow 不受影响（运维兜底全量强制）。
func (s *Scheduler) SetKeepaliveSmart(smart bool, days int) {
	if days <= 0 {
		days = 14
	}
	s.schedMu.Lock()
	s.kaSmart = smart
	s.smartDays = days
	s.schedMu.Unlock()
}

// SetProbeDeadHours 热更新死号探活时点（M8；空 = 关闭）。
func (s *Scheduler) SetProbeDeadHours(hours []int) {
	s.schedMu.Lock()
	s.probeHours = hours
	s.schedMu.Unlock()
}

// probeDeadHours 快照读取探活时点。
func (s *Scheduler) probeDeadHours() []int {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	return s.probeHours
}

// kaSnapshot 快照：保活模式 + 阈值时长。
func (s *Scheduler) kaSnapshot() (bool, time.Duration) {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	days := s.smartDays
	if days <= 0 {
		days = 14
	}
	return s.kaSmart, time.Duration(days) * 24 * time.Hour
}

func (s *Scheduler) Reconfigure(checkinHours, travelHours, activityHours, keepaliveHours, blackcatHours, growthHours []int,
	checkinDisabled, travelDisabled, activityDisabled, keepaliveDisabled, blackcatDisabled, growthDisabled bool) {
	s.schedMu.Lock()
	if len(checkinHours) > 0 {
		s.cfg.CheckinHours = checkinHours
	}
	if len(travelHours) > 0 {
		s.cfg.TravelHours = travelHours
	}
	if len(activityHours) > 0 {
		s.cfg.ActivityHours = activityHours
	}
	if len(keepaliveHours) > 0 {
		s.cfg.KeepaliveHours = keepaliveHours
	}
	if len(blackcatHours) > 0 {
		s.cfg.BlackcatHours = blackcatHours
	}
	if len(growthHours) > 0 {
		s.cfg.GrowthHours = growthHours
	}
	s.cfg.CheckinDisabled = checkinDisabled
	s.cfg.TravelDisabled = travelDisabled
	s.cfg.ActivityDisabled = activityDisabled
	s.cfg.KeepaliveDisabled = keepaliveDisabled
	s.cfg.BlackcatDisabled = blackcatDisabled
	s.cfg.GrowthDisabled = growthDisabled
	s.schedMu.Unlock()
	poke(s.rearmSchedule)
	poke(s.rearmBalance)
}

// poke 非阻塞发一次唤醒信号（已有待处理信号则忽略，语义等价）。
func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// nextFire 返回 now 之后最近的一个整点触发时间；hours 为**北京时间**小时（0-23）。
//
// 时点按上游自然日的钟点解释（CST），不按宿主时区：UTC 容器里配 hours=[10] 若用
// now.Location() 会跑在 CST 18:00（见 internal/cst 的包注释）。
func nextFire(now time.Time, hours []int) time.Time {
	var earliest time.Time
	local := now.In(cst.Loc)
	for _, h := range hours {
		t := time.Date(local.Year(), local.Month(), local.Day(), h, 0, 0, 0, cst.Loc)
		if !t.After(now) {
			t = t.Add(24 * time.Hour)
		}
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	return earliest
}

// taskKind 调度任务类型。
type taskKind int

const (
	taskCheckin taskKind = iota
	taskTravel
	taskActivity
	taskKeepalive
	taskBlackcat
	taskGrowth
)

// nextWake 返回 now 之后最近的唤醒时刻，以及该时刻需要执行的全部任务。
// 多类任务若配到同一小时（如签到与旅行都含 9），该时刻多类任务需一并执行。
// 已显式禁用的任务不进候选（nextFire 对其零值返回零时间，nextWake 再跳过零时点）。
func (s *Scheduler) nextWake(now time.Time) (time.Time, []taskKind) {
	slots := s.enabledSlots(now)
	var earliest time.Time
	for _, sl := range slots {
		if sl.at.IsZero() {
			continue
		}
		if earliest.IsZero() || sl.at.Before(earliest) {
			earliest = sl.at
		}
	}
	if earliest.IsZero() {
		return time.Time{}, nil
	}
	var kinds []taskKind
	for _, sl := range slots {
		if !sl.at.IsZero() && sl.at.Equal(earliest) {
			kinds = append(kinds, sl.kind)
		}
	}
	return earliest, kinds
}

// enabledSlots 返回启用任务的「下次触发时刻」快照（nextWake 与 missedToday 共用）。
// 排程参数在 schedMu 下快照，与 Reconfigure 的并发写隔离。
func (s *Scheduler) enabledSlots(now time.Time) []plannedSlot {
	s.schedMu.Lock()
	checkinHours, keepaliveHours, blackcatHours := s.cfg.CheckinHours, s.cfg.KeepaliveHours, s.cfg.BlackcatHours
	travelHours, activityHours := s.cfg.TravelHours, s.cfg.ActivityHours
	checkinOff, keepaliveOff, blackcatOff := s.cfg.CheckinDisabled, s.cfg.KeepaliveDisabled, s.cfg.BlackcatDisabled
	growthHours, growthOff := s.cfg.GrowthHours, s.cfg.GrowthDisabled
	travelOff, activityOff := s.cfg.TravelDisabled, s.cfg.ActivityDisabled
	s.schedMu.Unlock()

	out := make([]plannedSlot, 0, 6)
	if !checkinOff {
		out = append(out, plannedSlot{kind: taskCheckin, at: nextFire(now, checkinHours)})
	}
	if !travelOff {
		out = append(out, plannedSlot{kind: taskTravel, at: nextFire(now, travelHours)})
	}
	if !activityOff {
		out = append(out, plannedSlot{kind: taskActivity, at: nextFire(now, activityHours)})
	}
	if !keepaliveOff {
		out = append(out, plannedSlot{kind: taskKeepalive, at: nextFire(now, keepaliveHours)})
	}
	if !blackcatOff {
		out = append(out, plannedSlot{kind: taskBlackcat, at: nextFire(now, blackcatHours)})
	}
	if !growthOff {
		out = append(out, plannedSlot{kind: taskGrowth, at: nextFire(now, growthHours)})
	}
	return out
}

// plannedSlot 一个任务族的下一次触发时刻。
type plannedSlot struct {
	kind taskKind
	at   time.Time
}

// missedToday 返回「今天的时点已全部过去」的启用任务族（下一次触发已落到别的日子）。
//
// 进程停机跨过时点后重启时用它补跑——迟到唤醒补跑（waitSlot 的墙钟重判）只管
// 「进程活着、timer 被睡眠冻结」，管不到进程本身没在跑。各任务按天幂等，补一轮
// 无副作用；已补过的（runstamps 落盘记录）不再重复，避免反复重启把上游打成刷量。
//
// 判据只看「下一次触发是否落在今天」：跨零点重启时，昨夜那一轮不会被补——真有这种
// 重启再升级判据。
func (s *Scheduler) missedToday(now time.Time) []taskKind {
	var out []taskKind
	for _, sl := range s.enabledSlots(now) {
		if sl.at.IsZero() {
			continue // 未配小时数：本来就不跑
		}
		if sl.at.In(cst.Loc).Year() == now.In(cst.Loc).Year() &&
			sl.at.In(cst.Loc).YearDay() == now.In(cst.Loc).YearDay() {
			continue // 今天还有时点未到：交给正常排程
		}
		if s.ranToday(sl.kind, now) {
			continue // 今天已补跑过一轮：重启不该再把同样的请求打一遍
		}
		out = append(out, sl.kind)
	}
	return out
}

// wakeupGraceDelay 迟到唤醒补跑的派发前网络宽限：Windows Modern Standby exit 后
// 网络栈/DNS 1-2s 才恢复（issue #152 实测 dial tcp lookup no such host 与
// Kernel-Power 507 standby exit ≤1s 重合），宽限 5s 覆盖 90%+ 唤醒场景。
// 只对迟到补跑生效（准点触发零延迟），零配置。测试可缩短（与
// travelAccountDelay「测试可置 0」同口径）。
var wakeupGraceDelay = 5 * time.Second

// wakeupLateThreshold 迟到判定阈值：now 晚于槽位计划时刻超过 1s 才算迟到补跑。
// 毫秒级抖动（timer 正常触发的偏移量级）不算，避免准点触发被误宽限。
const wakeupLateThreshold = 1 * time.Second

// awaitWakeupGrace 迟到唤醒补跑派发前的网络宽限：槽位时刻已过点超过阈值
// （机器刚从睡眠唤醒）时先等满 wakeupGraceDelay 让网络栈/DNS 就绪再派发。
// 准点/阈值内抖动零延迟直接放行。ctx 取消立即返回 false（优雅停机不等宽限
// 睡满，本批放弃，下轮 nextWake 照旧从"现在"起算）。返回是否继续派发。
func awaitWakeupGrace(ctx context.Context, planned time.Time) bool {
	if late := time.Since(planned); late <= wakeupLateThreshold {
		return ctx.Err() == nil // 准点触发：零延迟放行
	}
	logx.Infof("wakeup grace %s: late catch-up for slot %s", wakeupGraceDelay, planned.Format("15:04"))
	return sleepCtx(ctx, wakeupGraceDelay)
}

// wallclockCheckStep 墙钟校验段长：等待槽位时单次 timer 的最大时长，每段醒来用
// 墙钟重判是否到点。值是「时点精度」与「空闲唤醒频率」的折中——60s 段内时点
// 偏差上限 60s，对签到/保活类任务足够。
const wallclockCheckStep = time.Minute

// slotWake waitSlot 的三态结果。
type slotWake int

const (
	slotFired  slotWake = iota // 墙钟已到达计划时点：补跑本批
	slotRearm                  // 排程已变（Reconfigure）：上层重算下一次唤醒
	slotCancel                 // ctx 取消：上层优雅退出
)

// waitSlot 分段等待到 next 的**墙钟**时刻（next 由 nextFire 用 time.Date 构造、
// 不携带单调读数，time.Until 对它是纯墙钟差）。
//
// 为什么不一把 time.NewTimer(time.Until(next)) 睡到底：timer 的等待基于单调时钟，
// macOS / Windows Modern Standby 睡眠会冻结它——睡眠时长不足整个等待时，fire
// 被顺延「睡眠时长」（墙钟已过点、timer 还要继续等），时点被错过且不会立即补跑；
// 睡眠时长超过整个等待时倒是无害的（唤醒瞬间 timer 到期，awaitWakeupGrace 补跑）。
// 分段睡、每段醒来用墙钟重判，把冻结的影响限制在一段之内：睡眠结束后的第一段
// 末尾必然发现「墙钟已越过时点」并立即补跑，偏差上限 = step + 睡眠落段余量。
//
// ctx 取消 / rearmSchedule（在线改配置重排）在每段的 select 里随时返回，段长
// 不影响两者响应性。返回三态见 slotWake。
func (s *Scheduler) waitSlot(ctx context.Context, next time.Time, step time.Duration) slotWake {
	for {
		wallRemain := time.Until(next)
		if wallRemain <= 0 {
			return slotFired
		}
		d := wallRemain
		if d > step {
			d = step
		}
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
			return slotCancel
		case <-s.rearmSchedule:
			timer.Stop()
			return slotRearm
		case <-timer.C:
			// 段末回到循环顶用墙钟重判：正常推进时若干段后到点；单调时钟被
			// 睡眠冻结时，墙钟大幅前进，至多一段之后即到点补跑。
		}
	}
}

// Run 主循环，阻塞直到 ctx 取消。
// Reconfigure 触发 rearmSchedule 时提前唤醒重算（新时点/开关立即生效）。
//
// 进入主循环前先做一次「启动补跑」：进程停机跨过今天的时点后重启，迟到唤醒补跑
// （waitSlot 的墙钟重判）管不到——那种机制只覆盖「进程活着、timer 被睡眠冻结」。
// 各任务按天幂等，补一轮无副作用；runstamps 落盘记录保证反复重启不会重复打上游。
func (s *Scheduler) Run(ctx context.Context) {
	s.catchUpMissed(ctx)
	for {
		next, kinds := s.nextWake(time.Now())
		if next.IsZero() {
			// 四类任务全部禁用：不空转，等重排通知（在线改配置重新启用）或退出信号。
			select {
			case <-ctx.Done():
				return
			case <-s.rearmSchedule:
				continue
			}
		}
		switch s.waitSlot(ctx, next, wallclockCheckStep) {
		case slotCancel:
			return
		case slotRearm:
			continue // 排程已变：重算下一次唤醒
		case slotFired:
			// 到点任务在排程时确定（不依赖唤醒时刻的小时数），迟到唤醒也不会漏跑。
			// 迟到唤醒（睡眠跨过槽位时刻，timer 在唤醒瞬间才到期）先等网络宽限：
			// 唤醒瞬间 DNS 未就绪，零宽限派发等于把唯一一次补跑机会打在注定失败
			// 的窗口里（issue #152）；准点触发零延迟不受影响。
			if !awaitWakeupGrace(ctx, next) {
				return // ctx 取消：放弃本批，优雅退出
			}
			// 唤醒时全部并行派发：每类一个 goroutine，慢任务族（如活跃上报
			// 多号 × 间隔 ≈ 数分钟睡眠）不再阻塞同槽其他任务族；返回前等全部
			// 任务收尾（下一轮 nextWake 照旧从"现在"起算，多轮重叠的风险与
			// 串行版相同——nextWake 只挑现在之后的时点）。
			s.runBatch(ctx, kinds)
		}
	}
}

// catchUpMissed 启动补跑：把「今天的时点已全部过去、且今天还没补过」的任务族跑一轮。
//
// 放在 Run 的最前面而不是另起 goroutine：补跑与正式排程共用同一批任务函数，并行
// 起步会让同一账号被并发签到两次（池侧有幂等保护，但白打一轮上游请求）。补跑结束后
// 再进主循环，两条路径天然串行。
//
// 补跑不阻塞主循环过久（最多一轮全账号任务，与一次正常时点同量级）；ctx 取消时
// runBatch 内部的任务会快速收尾。
func (s *Scheduler) catchUpMissed(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	// 池或上游未装配时不做补跑：生产 main 恒会注入，但裸构造的 Scheduler
	// （测试、或将来别的入口）不该因为补跑而空指针崩溃。排程本身照常运行。
	if s.cfg.Pool == nil || s.cfg.Upstream == nil {
		return
	}
	missed := s.missedToday(time.Now())
	if len(missed) == 0 {
		return
	}
	names := make([]string, 0, len(missed))
	for _, k := range missed {
		names = append(names, kindName[k])
	}
	logx.Infof("scheduler: 启动补跑 %d 类任务（今天的时点已过且未补跑）：%v", len(missed), names)
	s.runBatch(ctx, missed)
	// 落盘放在任务跑完之后：跑的过程中崩溃 = 标记未写 = 下次启动再补一轮，
	// 方向安全（宁可多补不可漏补）；反过来先写标记再跑，中途崩溃就永久漏了。
	s.markRan(missed, time.Now())
}

// runBatch 并行派发一批任务（同一唤醒时刻的多类任务），等全部完成返回。
// ctx 取消时由各任务内部的可取消等待快速收尾。
func (s *Scheduler) runBatch(ctx context.Context, kinds []taskKind) {
	var wg sync.WaitGroup
	for _, k := range kinds {
		wg.Add(1)
		go func(k taskKind) {
			defer wg.Done()
			switch k {
			case taskCheckin:
				s.runCheckinScheduled(ctx)
			case taskTravel:
				s.runTravelScheduled(ctx)
			case taskActivity:
				s.runActivity(ctx)
			case taskKeepalive:
				s.runKeepaliveScheduled(ctx)
			case taskBlackcat:
				s.runBlackcatScheduled(ctx)
			case taskGrowth:
				// 成长任务队列：回调在 panel 侧异步启动（返回不等执行完），nil 未挂载则跳过。
				s.schedMu.Lock()
				hook := s.cfg.GrowthHook
				s.schedMu.Unlock()
				if hook != nil {
					hook()
				}
			}
		}(k)
	}
	wg.Wait()
}

// sleepCtx 可取消的等待：ctx 取消立即返回 false（优雅停机不必等限速睡醒），
// 等满返回 true。d<=0 立即放行。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// RunCheckinNow 立即对所有账号执行签到 + 余额刷新 + 解冻。
// 冷却中的账号也参与（签到就是为了解冻它们）；禁用账号默认跳过——
// 若 schedule.include_disabled_in_tasks 打开则一并执行（禁用只关选号，不停保号）。
// 旅行已从签到剥离为独立排程（travel_hours），不再搭签到便车。
// 末尾追加连登管家（streak.go）：可兑换档位自动兑换 + 抽奖次数自动抽完——
// 连登兑换按天数解锁，挂在每日签到后即「到天数那天自动完成兑换→抽奖闭环」。
func (s *Scheduler) RunCheckinNow() {
	expiringSoon := s.ExpiringSoonWindow()
	for _, st := range s.cfg.Pool.List() {
		s.checkinOne(st, expiringSoon)
	}
	s.RunStreakBonusNow()
}

// checkinOne 单账号签到 + 分桶余额（从 RunCheckinNow 抽出：手动立即与定时抖动共用）。
// disabled 过滤与 global 门控在此处（调用方无需重复判定）。
func (s *Scheduler) checkinOne(st pool.Status, expiringSoon time.Duration) {
	if st.Disabled && !s.includeDisabledInTasks() {
		return
	}
	a := s.cfg.Pool.AuthByUID(st.UID)
	if a == nil || a.RefreshTokenValue() == "" {
		return
	}
	// D4 门控：realm=global 账号无签到体系，直接跳过（不发起任何上游调用，避免风控）。
	// 经 auth.Realm() 统一判定：逃生门（global.enabled=false）下 global 账号被降级为 cn、
	// 按 CN 处理——这是逃生门的刻意语义（纯 CN 部署锁死一切 global），与引用处一致。
	if a.IsGlobal() {
		return
	}
	if err := s.cfg.Upstream.DailyCheckin(a); err != nil {
		// "今天已签到"是幂等成功（上游对重复签到返回 code!=0），不再当失败打 error 行。
		if upstream.IsAlreadyCheckin(err) {
			s.cfg.Pool.NoteCheckinDone(st.UID)
			logx.Infof("checkin %s: 今天已签到（幂等）", logfmt.Label(st.UID, st.Nickname))
		} else {
			logx.Warnf("checkin %s: %v", logfmt.Label(st.UID, st.Nickname), err)
		}
		// 其余业务错误也继续走余额查询
	} else {
		// 首次签到成功此前静默——排查「签到到底跑没跑」时无迹可循（幂等行只在
		// 重复触发时出现），成功也落一行。
		s.cfg.Pool.NoteCheckinDone(st.UID)
		logx.Infof("checkin %s: 签到成功", logfmt.Label(st.UID, st.Nickname))
	}
	// 分桶查余额：配置窗口内的积分单独标记，同时记录最早未来到期批次。
	remain, total, expiring, earliestAt, earliestRemaining, err := s.cfg.Upstream.UserResourceDetailedWithExpiry(a, expiringSoon)
	if err != nil {
		logx.Warnf("user-resource %s: %v", logfmt.Label(st.UID, st.Nickname), err)
		return
	}
	s.cfg.Pool.ReenableIfCredits(st.UID, remain, total)
	s.cfg.Pool.SetCreditsDetailed(st.UID, remain, total, expiring, earliestAt, earliestRemaining)
}

// runCheckinScheduled 定时签到（M5 抖动版）：每号在自己的偏移点执行，消除齐射。
// streak 管家仍在全部账号完成后收尾一次。
func (s *Scheduler) runCheckinScheduled(ctx context.Context) {
	expiringSoon := s.ExpiringSoonWindow()
	start := time.Now()
	for _, st := range s.cfg.Pool.List() {
		if !s.sleepJitterKind(ctx, st.UID, st.Nickname, "checkin", start) {
			return // 优雅停机
		}
		s.checkinOne(st, expiringSoon)
	}
	s.RunStreakBonusNow()
}

// RunActivityNow 立即对池内所有可用账号执行一次对话活跃上报。
// 禁用账号默认跳过（schedule.include_disabled_in_tasks 打开时一并上报）；
// 无 AccessToken 的跳过；账号间限速 activityAccountDelay。
// CN 与 global 账号**都上报**（PR #45 实测国际版 /v2/report 在 workbuddy.ai 上
// code=0 OK，点亮连登）；一条上报同时点亮 growth 连登 + 解锁 first_buddy 任务。
// 上报成功后续跑 streak 自检（checkActivityStreak）：回读连登天数，发现
// 「上报 200 但 streak 没涨」的静默丢弃（只读 oracle，不做重试）。
// RunActivityNow 是无 ctx 的外部入口（面板/测试一次性触发）；排程主循环走
// runActivity（ctx 取消时立即放弃剩余账号，不等限速睡满）。
func (s *Scheduler) RunActivityNow() {
	s.runActivity(context.Background())
}

// runActivity 活跃上报遍历，随 ctx 取消立即退出。
// M5：每号先等到自己的抖动偏移点（jitter 关闭时维持原 first/限速行为）。
func (s *Scheduler) runActivity(ctx context.Context) {
	first := true
	start := time.Now()
	includeDisabled := s.includeDisabledInTasks()
	for _, st := range s.cfg.Pool.List() {
		if st.Disabled && !includeDisabled {
			continue
		}
		a := s.cfg.Pool.AuthByUID(st.UID)
		if a == nil || a.AccessTokenValue() == "" {
			continue
		}
		wait := s.jitterWaitFor(st.UID, "activity", start)
		if !first && wait < activityAccountDelay {
			wait = activityAccountDelay
		}
		if wait > 0 && !sleepCtx(ctx, wait) {
			return // 优雅停机：不等限速睡满，剩余账号下轮再报
		}
		first = false
		// global 账号同样上报（PR #45 实测国际版 /v2/report 在 workbuddy.ai 上 code=0 OK，
		// 点亮连登）；realmBase 路由/头由 upstream.billingJSON/BillingHeaders 按 realm 切，
		// 无需改动 upstream。此处曾按「D4 门控：global 无活跃体系」跳过 global，实测该
		// 判断不成立——国际版 /v2/report 可用，跳过即国际版账号永远点不亮连登（上游
		// a190252 同口径修复）。checkin/travel 的 global 门控不受影响，仍跳过。
		// 会话 ID 用官方形态（v4 UUID）。旧值是 `wb2api-<毫秒>`——项目缩写直接进上报体
		// （issue #51）；ReportChatActivity 把它写进 conversationId / parentConversationId。
		cid := session.NewConversationID()
		if err := s.cfg.Upstream.ReportChatActivity(a, cid, ""); err != nil {
			logx.Warnf("activity %s: %v", logfmt.Label(a.UID, a.Nickname), err)
			continue
		}
		s.checkActivityStreak(a) // 上报成功 → 回读 streak 自检
	}
}

// checkActivityStreak 上报成功后回读连登天数（只读 oracle，发现静默失败）。
// 背景：REPORT-active-map.md §2 实测「上报 200 但静默丢弃」（缺 userId 时 progress 不动），
// 上报 200 ≠ streak 计分——需要回读验证闭环。
// 异常检测口径：days==0 → warn（report OK but streak.days=0 (silent drop?)）；
// GET 失败 → warn 但不影响主流程（上报本身已成功，按天幂等，不做重试）。
// 日志每号一行、一眼可 grep：`activity %s: streak days=%d`（成功也打，方便对账）。
// 返回 true 表示「上报 OK 但 streak 可疑」（days==0 或回读失败），供测试断言。
func (s *Scheduler) checkActivityStreak(a *auth.Auth) bool {
	days, err := s.cfg.Upstream.GrowthStreak(a)
	if err != nil {
		logx.Warnf("activity %s: streak check failed (report OK): %v", logfmt.Label(a.UID, a.Nickname), err)
		return true
	}
	if days == 0 {
		logx.Warnf("activity %s: report OK but streak.days=0 (silent drop?)", logfmt.Label(a.UID, a.Nickname))
		return true
	}
	logx.Infof("activity %s: streak days=%d", logfmt.Label(a.UID, a.Nickname), days)
	return false
}

// RunKeepaliveNow 立即对所有账号刷新 token（手动入口，**始终覆盖禁用号**）。
// 这是运维的「兜底判词」通道：上游批量清 session 后，需要能对已判死号当场问一次
// 上游「到底还认不认」，据此决定重登还是继续等。此前这里复用
// include_disabled_in_tasks（默认 false），导致注释写着「全量强制」而实现直接跳过
// 禁用号，误判号无法自愈（参照上游 issue #296 同款缺陷）。
// 排程路径仍尊重 include_disabled_in_tasks，不给四类任务全开（请求量成本）。
// 12153 禁用走 Pool.NoteSessionDead 的**连续计数**语义：一次刷新失败不再立即杀号，
// 连续 sessionDeadThreshold 次（3 次）才禁用（P0-1：13 个 disabled 号全是历史误判）。
// 刷新成功 → ClearSessionDead 清计数（错误判定的账号有复活路径）。
func (s *Scheduler) RunKeepaliveNow() {
	for _, st := range s.cfg.Pool.List() {
		a := s.cfg.Pool.AuthByUID(st.UID)
		if a == nil || a.RefreshTokenValue() == "" {
			continue
		}
		s.keepaliveOne(st, a)
	}
}

// keepaliveOne 单账号强制刷新 + 12153 连续计数 + M7 失败退避（手动/定时/退避驱动共用）。
// 12153 禁用走 Pool.NoteSessionDead 的**连续计数**语义：一次刷新失败不再立即杀号，
// 连续 sessionDeadThreshold 次（3 次）才禁用（P0-1：13 个 disabled 号全是历史误判）。
// 刷新成功 → ClearSessionDead 清计数 + 清退避；非 session dead 的失败（网络/5xx）
// 进退避表（30m/2h/6h/24h 封顶），由余额刷新循环驱动重试，避免「一轮失败要等 24h」。
// session dead 不进退避：死号重试无意义，走连续计数。
func (s *Scheduler) keepaliveOne(st pool.Status, a *auth.Auth) {
	if err := s.cfg.Upstream.RefreshToken(a, "keepalive"); err != nil {
		logx.Warnf("keepalive %s: %v", logfmt.Label(st.UID, st.Nickname), err)
		var ue *upstream.Error
		if errors.As(err, &ue) && ue.Kind == upstream.ErrSessionDead {
			s.clearKaBackoff(st.UID)
			// 先打「不可续期」标记再计数禁用：AT 未过期时该号仍能接流量，
			// 面板要能立刻区分「还能用几天」与「已经不能用」（上游 issue #296）。
			s.cfg.Pool.MarkRenewDead(st.UID, a.AccessTokenExpiresAt())
			if !st.Disabled {
				if s.cfg.Pool.NoteSessionDead(st.UID) {
					logx.Errorf("keepalive %s: 连续 %d 次 12153 session dead — 禁用", logfmt.Label(st.UID, st.Nickname), pool.SessionDeadThreshold())
				}
			}
			return
		}
		s.pushKaBackoff(st.UID)
		return
	}
	s.cfg.Pool.ClearSessionDead(st.UID) // 刷新成功清误判计数，失败不该累计
	s.clearKaBackoff(st.UID)
	if err := a.SaveAtomicRetry(); err != nil {
		logx.Warnf("keepalive %s save: %v", logfmt.Label(st.UID, st.Nickname), err)
	}
}

// runKeepaliveScheduled 定时保活（M5 抖动 + M7 smart 过滤）：
// smart 模式只刷 ExpiresAt 距今 < 阈值的账号，其余跳过并汇总一行日志。
func (s *Scheduler) runKeepaliveScheduled(ctx context.Context) {
	smart, within := s.kaSnapshot()
	start := time.Now()
	skipped, done := 0, 0
	for _, st := range s.cfg.Pool.List() {
		if st.Disabled && !s.includeDisabledInTasks() {
			continue
		}
		a := s.cfg.Pool.AuthByUID(st.UID)
		if a == nil || a.RefreshTokenValue() == "" {
			continue
		}
		if smart && !a.NeedsRefresh(within) {
			skipped++
			continue
		}
		if !s.sleepJitterKind(ctx, st.UID, st.Nickname, "keepalive", start) {
			return
		}
		s.keepaliveOne(st, a)
		done++
	}
	if smart {
		logx.Infof("keepalive: smart 模式 %d 刷新 / %d 跳过（RT 距过期超阈值）", done, skipped)
	}
}

// pushKaBackoff 保活失败进退避：30m → 2h → 6h → 24h 封顶。
func (s *Scheduler) pushKaBackoff(uid string) {
	s.kaMu.Lock()
	defer s.kaMu.Unlock()
	if s.kaBackoff == nil {
		s.kaBackoff = make(map[string]kaBack)
	}
	b := s.kaBackoff[uid]
	b.tries++
	d := []time.Duration{30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}[min(b.tries-1, 3)]
	b.nextAt = time.Now().Add(d)
	s.kaBackoff[uid] = b
}

// clearKaBackoff 刷新成功清退避。
func (s *Scheduler) clearKaBackoff(uid string) {
	s.kaMu.Lock()
	defer s.kaMu.Unlock()
	delete(s.kaBackoff, uid)
}

// driveKeepaliveBackoff 退避到期项重试（StartBalanceRefresh 每轮驱动）。
// 到期项直接执行——本就零散，无需再抖动。返回重试数。
func (s *Scheduler) driveKeepaliveBackoff() int {
	now := time.Now()
	s.kaMu.Lock()
	var due []string
	for uid, b := range s.kaBackoff {
		if now.After(b.nextAt) {
			due = append(due, uid)
		}
	}
	s.kaMu.Unlock()
	for _, uid := range due {
		st, ok := s.cfg.Pool.Status(uid)
		a := s.cfg.Pool.AuthByUID(uid)
		if !ok || a == nil {
			s.clearKaBackoff(uid)
			continue
		}
		logx.Infof("keepalive %s: 退避重试（第 %d 次）", logfmt.Label(uid, st.Nickname), s.kaBackTries(uid))
		s.keepaliveOne(st, a)
	}
	return len(due)
}

// KeepaliveStats 保活可观测快照（/status 透出）。
type KeepaliveStats struct {
	Smart      bool `json:"smart"`       // smart 模式开关
	SmartDays  int  `json:"smart_days"`  // 阈值（天）
	BackoffNum int  `json:"backoff_num"` // 退避表规模（等待重试的账号数）
}

// Stats 返回保活可观测快照。
func (s *Scheduler) KeepaliveStats() KeepaliveStats {
	smart, _ := s.kaSnapshot()
	s.kaMu.Lock()
	n := len(s.kaBackoff)
	s.kaMu.Unlock()
	days := s.smartDaysSnapshot()
	return KeepaliveStats{Smart: smart, SmartDays: days, BackoffNum: n}
}

// smartDaysSnapshot 读阈值天数。
func (s *Scheduler) smartDaysSnapshot() int {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	if s.smartDays <= 0 {
		return 14
	}
	return s.smartDays
}

// kaBackTries 读取当前退避次数（日志用）。
func (s *Scheduler) kaBackTries(uid string) int {
	s.kaMu.Lock()
	defer s.kaMu.Unlock()
	return s.kaBackoff[uid].tries
}

// RunBalanceRefreshNow 并发查询余额并更新池内 credits。
// 账号范围：默认跳过禁用账号；schedule.include_disabled_in_tasks 打开时一并刷新
// （轮换用法下据此判断下一个该启用谁）。注意 ReenableIfCredits 对 disabled 是
// no-op，所以本开关**不会**导致禁用号被自动解冻——它只让已有账号的积分保持新鲜。
// 解冻语义与签到一致（ReenableIfCredits：余额 > 0 的冷却账号自动解冻），
// 但不做签到、不刷新 token——只让"积分"这个观测量保持新鲜。
// 供两类入口复用：后台周期任务（StartBalanceRefresh）与面板手动全量刷新。
func (s *Scheduler) RunBalanceRefreshNow() {
	var wg sync.WaitGroup
	expiringSoon := s.ExpiringSoonWindow()
	includeDisabled := s.includeDisabledInTasks()
	// 并发上限 + 号间微延迟（200-600ms 随机）：此前全池 goroutine 瞬时齐射——M5
	// 抖动消的是「任务时点齐射」，这里漏了「轮询内齐射」；每 10 分钟一次全池
	// 同时打余额端点同样是上游可观测的批量特征。
	sem := make(chan struct{}, 4)
	first := true
	for _, st := range s.cfg.Pool.List() {
		if st.Disabled && !includeDisabled {
			continue
		}
		a := s.cfg.Pool.AuthByUID(st.UID)
		if a == nil {
			continue
		}
		if !first {
			time.Sleep(time.Duration(200+rand.Int64N(400)) * time.Millisecond)
		}
		first = false
		wg.Add(1)
		go func(a *auth.Auth, uid string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			remain, total, expiring, earliestAt, earliestRemaining, err := s.cfg.Upstream.UserResourceDetailedWithExpiry(a, expiringSoon)
			if err != nil {
				logx.Warnf("balance %s: %v", logfmt.Label(uid, a.Nickname), err)
				s.noteBalanceAuthFailure(a, uid, err)
				return
			}
			s.cfg.Pool.ReenableIfCredits(uid, remain, total)
			s.cfg.Pool.SetCreditsDetailed(uid, remain, total, expiring, earliestAt, earliestRemaining)
			// 会员档位（计费摘要，hub #621 同语义）：CST 一天一次；失败保留旧值
			// 不写结论（401/非 0 code/网络错误绝不当成「免费」）。摘要端点与余额
			// 同族，靠天节流避免高频轮询成为上游可观测特征。
			if s.cfg.Pool.TierNeedsFetch(uid) {
				if mt, terr := s.cfg.Upstream.UserResourceSummary(a); terr == nil {
					s.cfg.Pool.SetTier(uid, mt.Paid, mt.Pkg)
					logx.Infof("member-tier %s: %s（%s）", logfmt.Label(uid, a.Nickname),
						map[bool]string{true: "paid", false: "free"}[mt.Paid], mt.Pkg)
				} else {
					logx.Warnf("member-tier %s: 读取失败，保留旧值: %v", logfmt.Label(uid, a.Nickname), terr)
				}
			}
		}(a, st.UID)
	}
	wg.Wait()
}

// StartBalanceRefresh 后台周期性余额刷新（独立 ticker goroutine，ctx 取消即停）。
// interval<=0 不启动（schedule.balance_refresh_enabled=false 时 main 不调用即可）。
// 独立于 Run 的小时制排程：余额是分钟级观测量，不值得为它扩展 nextFire 的粒度。
// 运行期可用 SetBalanceInterval 热改间隔（下一轮生效）。
func (s *Scheduler) StartBalanceRefresh(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	s.balanceInterval.Store(int64(interval))
	go func() {
		var logged time.Duration
		for {
			cur := time.Duration(s.balanceInterval.Load())
			if cur != logged {
				logx.Infof("scheduler: 余额后台刷新每 %s（暂停中显示 0s）", cur)
				logged = cur
			}
			if cur <= 0 {
				// 被热改暂停：等重排通知（重新启用时唤醒）或退出。
				select {
				case <-ctx.Done():
					return
				case <-s.rearmBalance:
					continue
				}
			}
			timer := time.NewTimer(cur)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-s.rearmBalance:
				timer.Stop() // 间隔已变：立刻按新值重算
			case <-timer.C:
				s.RunBalanceRefreshNow()
				s.driveKeepaliveBackoff() // M7：保活失败退避到期重试
				s.driveProbeDead()        // M8：到点探测 session dead 死号
			}
		}
	}()
}

// SetBalanceInterval 热改余额刷新间隔；<=0 表示暂停循环（面板关闭该开关时）。
func (s *Scheduler) SetBalanceInterval(d time.Duration) {
	if d < 0 {
		d = 0
	}
	s.balanceInterval.Store(int64(d))
	poke(s.rearmBalance)
}
