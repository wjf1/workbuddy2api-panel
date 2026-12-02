// config.go 加载 JSON 配置 + 环境变量覆盖。
package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/prompt"
	"github.com/linguo2625469/workbuddy2api-panel/internal/safefile"
)

// Config 顶层配置。
type Config struct {
	Listen    string `json:"listen"`     // ":7863"
	APIKey    string `json:"api_key"`    // 空 = 不鉴权
	AuthDir   string `json:"auth_dir"`   // ./auths
	StateFile string `json:"state_file"` // ./data/state.json

	// SecretKey 可选：非空时 auths/*.json 以 AES-256-GCM 加密落盘（信封格式，见
	// internal/auth/crypto.go）。空 = 明文（历史行为，插件可读契约不变）。
	// 任意长度，内部 SHA-256 派生 32 字节。**改密钥前必须先备份 auths/——旧文件
	// 将无法解密**。推荐用 WB2A_SECRET_KEY 环境变量注入，避免密钥进 config.json。
	SecretKey string `json:"secret_key,omitempty"`

	Panel struct {
		// PackageDetailLimit 积分构成页单账号默认展示的最近到期包数；<=0 回落 5。
		PackageDetailLimit int `json:"package_detail_limit"`
	} `json:"panel"`

	Logging struct {
		// RequestArchiveEnabled 请求元数据 JSONL 归档开关，缺省 true。
		RequestArchiveEnabled bool `json:"request_archive_enabled"`
		// RequestRetentionDays 归档保留天数，缺省 7；<=0 回落默认。
		RequestRetentionDays int `json:"request_retention_days"`
		// RequestArchiveMaxMB 归档总上限（MiB），缺省 100；<=0 回落默认。
		RequestArchiveMaxMB int `json:"request_archive_max_mb"`
		// RequestClientInfo 是否在请求日志（归档事件 + stdout 流水行 + 面板运行
		// 日志）里记录调用来源：客户端 IP 与 User-Agent。缺省 true。
		//
		// 为什么做成开关而不是恒开：来源信息是排查"谁在打网关"的第一手线索，
		// 但它比 token 计数敏感（IP 属个人信息），共享部署/多租户场景可能需要
		// 关掉。关闭后 Event.ClientIP/UserAgent 保持为空，归档里不出现该字段。
		// 热生效（经 livecfg 快照），无需重启。
		RequestClientInfo bool `json:"request_client_info"`
		// AdminAuditPath 管理操作审计日志路径（JSONL 追加写）。空 = 不审计。
		//
		// 与 request_archive（推理请求流水）是两件事：审计记的是**管理写操作**
		// （补跑排程、改配置、增删账号），用于事后追责「谁用什么 key 干了什么」。
		// 只落 key 的 sha256 前 4 字节指纹，不可还原原文。
		// 缺省关闭（空串）——开启需显式配路径，零行为变更。
		AdminAuditPath string `json:"admin_audit_path"`
	} `json:"logging"`

	Server struct {
		// ReadTimeout 入站请求读取（含 body 上传）总时长上限（issue #100）。
		// http.Server 的 ReadTimeout 覆盖整个请求读取：大上下文/文件块请求经
		// 反代链转发时上传可超过旧固定值 60s，被掐后客户端拿到
		// 400 "read body: ... i/o timeout"。缺省 "300s"；"0" = 不限制
		//（慢速 body 可无限占用连接，自担风险）；改动需重启进程。
		ReadTimeout string `json:"read_timeout"` // "300s"；"0" = 不限制
		// MaxBodyMB 入站请求体大小上限（MB），对 /v1/chat/completions 与
		// /v1/messages（含 count_tokens）生效。**缺省 0 = 不限制**（与
		// max_body_mb 移除后的现状完全一致，零行为差异）；只在显式配 >0 时
		// 才套 http.MaxBytesReader，超限就地 413，不打上游、不罚号。
		// 负数按 0 处理（normalize）。改动需重启进程。
		MaxBodyMB int `json:"max_body_mb"`
		// RateLimitRPS 入站限流速率（桶按 TCP 对端主机划分，单位：请求/秒）。
		// **缺省 0 = 不限制**（零行为差异）；只作用于 /v1/chat/completions、
		// /v1/models、/v1/messages、/v1/messages/count_tokens，不含 /status 与
		// /healthz——监控轮询与探活被限流会被误判成服务挂了。负数按 0 处理。
		// 与 max_body_mb 配套：一个管"单请求多大"，一个管"单客户端多快"。
		// 改动需重启进程。
		RateLimitRPS float64 `json:"rate_limit_rps"`
		// RateLimitBurst 令牌桶容量（允许的瞬时突发）。<=0 时取 ceil(rps)，至少 1。
		RateLimitBurst int `json:"rate_limit_burst"`
		// DebugAddr 可选诊断监听地址（pprof + /metrics），**默认空 = 不启动**。
		// 例："127.0.0.1:7864"。刻意独立成第二个端口而不是挂在主 mux：pprof 无鉴权，
		// profile 能导出 CPU/heap 采样，heap 里含请求体与账号 token；主端口通常对外
		// 暴露，挂上去等于开了个读内存的后门。建议只绑回环地址。
		// 改动需重启进程。
		DebugAddr string `json:"debug_addr"`
		// AllowedIPs 入站来源 IP 白名单（CIDR 或精确 IP，空 = 不启用）。
		// 启用后仅命中来源可访问 /v1/* 推理端点与 /panel/* 面板；/healthz 与
		// /status 不受限（探活被拦会被误判成服务挂了）。回环地址（127.0.0.0/8、
		// ::1）始终放行——本机面板与回环客户端不被自己锁门外。改动需重启进程。
		AllowedIPs []string `json:"allowed_ips"`
	} `json:"server"`

	Cooldown struct {
		// hard_credit / err_threshold / err_cooldown 三个历史键已退役：
		// 硬冷却固定为次日 04:00（CooldownUntilTomorrow4AM），连续错误语义并入熔断器。
		// 旧 config 中的这些键因 JSON 未知字段而自然忽略，不报错。
		SoftRate string `json:"soft_rate"` // "600s"，软限流冷却基数
		// SoftRateMax 软冷却指数退避的封顶，默认 "2h"。
		// 空值回落默认，非法值报错（处理风格同 soft_rate）。
		SoftRateMax string `json:"soft_rate_max"` // "2h"
	} `json:"cooldown"`

	Schedule struct {
		CheckinHours   []int `json:"checkin_hours"`   // [9,21]
		TravelHours    []int `json:"travel_hours"`    // [9,21]
		ActivityHours  []int `json:"activity_hours"`  // [10]
		KeepaliveHours []int `json:"keepalive_hours"` // [22]
		BlackcatHours  []int `json:"blackcat_hours"`  // [23] 夜猫子窗口（23:00–08:00 计数）
		GrowthHours    []int `json:"growth_hours"`    // [1] 成长任务队列（Sequential 族每日零点解锁，01:00 自动扫描执行）
		// CheckinEnabled/TravelEnabled/ActivityEnabled/KeepaliveEnabled/BlackcatEnabled 显式禁用开关（缺省 true）。
		//
		// 为什么用独立 bool 而不是空数组/哨兵值表意"禁用"：
		//   - 空数组与 null 在老语义里已被"未配置 → 回落默认"占用，改判会静默翻转
		//     所有老 config 的行为（用户只想删掉一行，结果关掉了签到）；bool 缺省 true
		//     则对老配置零影响，向后完全兼容。
		//   - 开关与取值解耦：禁用时仍保留用户显式配的小时，重新启用无需补配。
		//   - 无需猜测哨兵（[-1] 之类），非法小时一律报错并提示改用本开关。
		// 旧 config 里的该键因 JSON 未知字段而自然忽略，不报错。
		CheckinEnabled   bool `json:"checkin_enabled"`   // 缺省 true；false = 关签到
		TravelEnabled    bool `json:"travel_enabled"`    // 缺省 true；false = 完全停猫猫旅行
		ActivityEnabled  bool `json:"activity_enabled"`  // 缺省 true；false = 停活跃上报
		KeepaliveEnabled bool `json:"keepalive_enabled"` // 缺省 true；false = 关 token 保活
		BlackcatEnabled  bool `json:"blackcat_enabled"`  // 缺省 true；false = 关夜猫子
		GrowthEnabled    bool `json:"growth_enabled"`    // 缺省 true；false = 关成长任务自动排程

		// IncludeDisabledInTasks 让「保号类」定时任务（签到 / 活跃上报 / token 保活 /
		// 余额刷新）对**已禁用（disabled）**的账号也执行。
		//
		// 为什么需要它：面板「禁用」的语义是「不再参与选号」（见面板确认文案），但这四类
		// 任务此前一律 `if st.Disabled { continue }`，等于把「停用流量」放大成「停止一切
		// 上游保号行为」——被禁用的号拿不到签到积分、不续 token、余额也不再刷新；而
		// ReenableIfCredits 明确不复活 disabled 账号（见 pool.state.go），于是签到这条唯一
		// 的自动回血路径也断了，账号只能靠人工「解冻」回来。
		//
		// 对「一次只放开一个号、用禁用做流量开关」的轮换用法（同 IP 多号防风控），闲置
		// 待命的号恰恰是最需要签到的那批——本开关即为该用法提供出口。
		//
		// 缺省 false = 保持既有行为，对老配置零影响。打开后禁用号仍会签到 / 保活，但
		// **依旧不参与选号**：pool 选号侧的 disabled 过滤不受本开关影响。
		IncludeDisabledInTasks bool `json:"include_disabled_in_tasks"`

		// JitterMinutes 定时保号任务的时点抖动窗口（M5，分钟）：每号在
		// [0, J) 内按 hash(uid|日期) 分散执行，消除「整点齐射」风控特征。
		// 0 = 关闭（回到齐射）。默认 20。热生效。
		JitterMinutes int `json:"jitter_minutes"`

		// KeepaliveMode 保活模式（M7）："daily"（默认，每日全量强刷，现状语义）|
		// "smart"（只刷 ExpiresAt 距今 < smart_keepalive_days 的号；RT 恒 60 天
		// 滚动，每日全量强刷 ≈97% 是冗余上游调用）。手动「全部保活」不受影响。
		KeepaliveMode string `json:"keepalive_mode"`
		// SmartKeepaliveDays smart 模式阈值（天），默认 14。
		SmartKeepaliveDays int `json:"smart_keepalive_days"`

		// ProbeDeadHours 死号探活时点（M8，CST 小时；空 = 默认关闭）。对 session
		// dead 禁用号 refresh 探测，上游误吊销解除即自动复活 + webhook。开启后
		// 依赖余额刷新循环驱动（balance_refresh_enabled=true）。
		ProbeDeadHours []int `json:"probe_dead_hours"`

		// 余额后台周期刷新：两次签到时点之间 credits 也能保持新鲜（面板/状态观测用）。
		// 解冻语义同签到（余额 > 0 的冷却账号自动解冻），但不做签到不刷 token。
		BalanceRefreshEnabled bool `json:"balance_refresh_enabled"` // 缺省 true；false = 关闭
		BalanceRefreshMinutes int  `json:"balance_refresh_minutes"` // 缺省 5；<=0 回落 5
	} `json:"schedule"`

	Trash struct {
		// RetentionDays 回收站保留天数：面板「移除账号」的凭证文件在 data/trash/
		// 保留多久，过期自动清理。缺省 30；<=0 = 永久保留（仅手动清空）。
		RetentionDays int `json:"retention_days"`
	} `json:"trash"`

	Backup struct {
		// Enabled 每日定时备份开关（缺省 true）：把 auths/*.json + state.json 打包为
		// zip 落 data/backups/。刻意不含 config.json（内有 api_key 明文）。
		Enabled bool `json:"enabled"`
		// Hour 每日触发的本地整点（0-23），缺省 3（凌晨低峰）。非法值回落 3。
		// 热生效（panel.SetBackupSettings）。
		Hour int `json:"hour"`
		// Keep 备份保留份数（超出删最旧），缺省 7；<=0 = 不轮转。热生效。
		Keep int `json:"keep"`
	} `json:"backup"`

	Search struct {
		// Enabled 服务端 web_search 工具开关（/v1/messages，供 ZCode/Claude Code
		// 等 Anthropic 协议客户端的原生联网搜索）。缺省 true：网关注自执行检索
		// （360 搜索抓取，见 internal/websearch）；false = 请求里的 web_search
		// 服务端工具被剥离，模型照常作答（不报错）。
		Enabled bool `json:"enabled"`
		// MaxResults 单次检索返回条数（缺省 5，钳制 1..10）。
		MaxResults int `json:"max_results"`
		// TimeoutSeconds 单次检索超时秒（缺省 10，钳制 1..60）。
		TimeoutSeconds int `json:"timeout_seconds"`
	} `json:"search"`

	Global struct {
		// Enabled global realm 路由开关。缺省 true：Realm() 正常把 realm=global/
		// domain=workbuddy.ai 的账号判为 global 并路由 global base/路径。
		// 显式 "enabled": false 关闭（逃生门，纯 CN 锁定：即便 auth 写了 realm=global
		// 也不路由，auth.Realm() 双保险的第一道闸）。纯 CN 部署行为不变：CN 账号
		// 恒判 cn，global base 只在 realm=global 的账号上被使用。
		Enabled bool `json:"enabled"`
		// ChatBase / BillingBase 国际版上游 base 覆盖；空 = 回落内置默认
		// https://www.workbuddy.ai（internal/upstream.defaultGlobalBase）。
		ChatBase    string `json:"chat_base"`
		BillingBase string `json:"billing_base"`
	} `json:"global"`

	Upstream struct {
		// TimeoutSeconds 短 RPC（refresh/checkin/balance/FetchModels）总时长上限，默认 120。
		TimeoutSeconds int `json:"timeout_seconds"`
		// HeaderTimeoutSeconds 聊天 SSE 首字节前（响应头）上限；<=0 回落 TimeoutSeconds。
		HeaderTimeoutSeconds int `json:"header_timeout_seconds"`
		// IdleTimeoutSeconds 聊天 SSE 流中空闲上限（活跃吐数据续命不掐）；<=0 回落默认 300。
		IdleTimeoutSeconds int `json:"idle_timeout_seconds"`
		// UserAgent 出站 User-Agent 显式覆盖（非空时全路径生效，优先于默认三段式）。
		// 全部出站请求生效：chat/refresh/checkin/balance/report/travel/FetchModels。
		// 默认值已对齐官方 WorkBuddy 桌面形态（三段式），用户仍可配完全自定义值改写。
		UserAgent string `json:"user_agent"`
		// ClientVersion WorkBuddy 客户端版本段（出站 UA 的 `WorkBuddy/<ver>` 与归属头
		// X-IDE-Version）。空 = 内置默认（对齐官方 5.5.4 分发包）。
		ClientVersion string `json:"client_version"`
		// CliVersion 出站 UA 中 `CLI/<ver>` 段的版本。空 = 内置默认（官方内置 CLI 2.137.1）。
		CliVersion string `json:"cli_version"`
		// ClientName 用量归属头取值（X-Product / X-IDE-Name / X-IDE-Type / X-IDE-Version）。
		// 空 = 旧行为 X-Product="SaaS" 不设 X-IDE-*；配 "WorkBuddy" 则四头跟随。
		ClientName string `json:"client_name"`
		// DeviceToken 设备风控 Token（X-Device-Token 头）全局兜底；空 = 不注入。
		// 每号 auth 文件的 device_token 键优先于本项。
		DeviceToken string `json:"device_token"`
		// DeviceTokenFile device token 文件路径兜底（宿主落盘的桌面端 token，5 分钟读取缓存）。
		DeviceTokenFile string `json:"device_token_file"`
		// PassthroughIP 是否透传客户端 IP 给上游（默认 false，反代安全边界）。
		PassthroughIP bool `json:"passthrough_ip"`
		// DumpDir 非空时把 chat 请求的出站报文 + 上游原始响应落盘（诊断用，见
		// internal/upstream/dump.go）。默认空 = 不落盘：正文含用户提示词。
		DumpDir string `json:"dump_dir"`
		// DumpMaxBytes 落盘文件里「出站请求体」片段的上限，默认 262144（256 KB）。
		// 长会话把 tools 定义排在几百条 messages 之后，256 KB 常在中途截断，
		// 排障时看不到工具声明（issue #44 的反馈）。0 = 用默认值。
		DumpMaxBytes int `json:"dump_max_bytes"`
		// RestrictionHoldSeconds 11140 风控连坐的全池暂停时长（秒），默认 1800。
		// 上游把「账号存在异常行为」（403 / code 11140）判在**设备与出口**上而非
		// 单个账号：命中后继续换号只会把下一个号也送进去（上游实测过一次任务
		// 7 个号全封）。窗口内 ≥2 个不同账号被限即暂停全池派发，期间请求 503 +
		// Retry-After 快速失败。设 0 = 关闭全池暂停（仍保留「命中即停手不换号」）。
		RestrictionHoldSeconds int `json:"restriction_hold_seconds"`
	} `json:"upstream"`

	Features struct {
		// SanitizeBlacklistFingerprints 出站请求体黑名单指纹脱敏（默认 true；false 完全还原）。
		SanitizeBlacklistFingerprints bool `json:"sanitize_blacklist_fingerprints"`
		// StripToolMetadata 出站请求体剥除 tool-call 的追踪 metaData（默认 false = 透传）。
		// 关闭时出站报文与历史行为逐字节一致；开启后每条历史消息可省数十 KB 上下文。
		StripToolMetadata bool `json:"strip_tool_metadata"`
	} `json:"features"`

	Models struct {
		// Hidden 不对外暴露的模型黑名单。裸名=两域都藏；"cn:xxx"/"global:xxx"=只藏该域。
		// 生效点：GET /v1/models 列表过滤 + POST /v1/chat/completions 点名拒绝
		// （只藏列表不够——知道名字仍可硬调）。面板保存后经 livecfg 热生效，无需重启。
		Hidden []string `json:"hidden"`
		// Aliases 模型映射表："客户端名=真实模型名" 条目数组，与 Hidden 同存储形态
		// （数组整体覆盖，面板删条目无需重启）。键：裸名=两域生效，"cn:x"/"global:x"
		// =只在该域生效；键大小写不敏感。值可带 realm 前缀实现跨域指向
		// （"my-glm": "global:glm-5.2"）。生效点：chat 请求解析 realm/裸名之后、
		// 隐藏检查/选号/出站 body 之前整体替换；被映射到的目标仍受 Hidden 约束
		// （别名不能绕过黑名单）。响应回显客户端原发名，选号/账本按实际生效模型名。
		// 面板保存后经 livecfg 热生效，无需重启。
		Aliases []string `json:"aliases"`
		// Whitelist 模型白名单（空 = 不启用，与 Hidden 黑名单并存、先白后黑）。
		// 启用后仅名单内模型可用：列表只列白名单内（再减 Hidden），点名调用
		// 白名单外直接拒绝。条目口径与 Hidden 相同（裸名两域、"cn:x"/"global:x"
		// 单域）；面板保存后热生效。
		Whitelist []string `json:"whitelist"`
	} `json:"models"`

	// KeyGroups 密钥分组分发（空 = 单密钥模式）。每组一个独立 API key，可绑定
	// 模型白名单子集与组级 RPM 限流；主 api_key 始终有效（管理面/旧客户端）。
	// 命中组的请求在 chat 点名与 /v1/models 列表两侧都被收窄到组内模型。
	// 面板保存后经 livecfg 热生效，无需重启。
	KeyGroups []livecfg.KeyGroup `json:"key_groups"`

	Prompt struct {
		// Mode passthrough（默认）= 透传客户端原始 system（降级重试仍会切到 Degraded）；
		// custom = 网关用自有系统提示词替换客户端 system/developer；
		// append = 两者并用：开头连续 system/developer 块后插网关 system，既有消息逐字不动（issue #129）。
		Mode string `json:"mode"` // "passthrough" / "custom" / "append"
		// File 提示词文件路径；空 = 内置默认 defaultprompt.md；
		// 路径非空但不可读 → 启动报错（fail fast，避免静默回落到内置默认）。
		File string `json:"file"`
	} `json:"prompt"`

	// PromptText 解析后的系统提示词文本（custom/append 模式使用）。
	PromptText string `json:"-"`

	Upstash struct {
		URL   string `json:"url"`   // 空 = 纯内存模式；支持完整 rediss:// URL 或 https://xxx.upstash.io host
		Token string `json:"token"` // url 非完整连接串时用于组装 rediss://default:<token>@<host>:6379
	} `json:"upstash"`

	Pool struct {
		MaxInFlight        int    `json:"max_in_flight"`        // 单账号最大在途请求数，0 = 不限
		MaxInFlightGlobal  int    `json:"max_in_flight_global"` // global 域单账号在途上限（WAF 风控紧域压低并发），0 = 回落默认 2
		BreakerThreshold   int    `json:"breaker_threshold"`    // 连续失败次数触发熔断，默认 3
		BreakerCooldown    string `json:"breaker_cooldown"`     // 基础熔断时长，默认 "30m"
		BreakerCooldownMax string `json:"breaker_cooldown_max"` // 指数退避封顶，默认 "6h"
		// 连败降权（issue #114）：ErrClient/传输层这类「不罚号」失败连续计数，达阈
		// 临时出池。与冷却/熔断并存取更长者不叠加。默认 5 次 / 10m。
		DegradeThreshold   int     `json:"degrade_threshold"`    // 连败次数触发降权，默认 5
		DegradeCooldown    string  `json:"degrade_cooldown"`     // 降权时长（固定，非指数退避），默认 "10m"
		DegradeCooldownMax string  `json:"degrade_cooldown_max"` // 降权时长的上限钳制，默认 "2h"（仅当 cooldown 超该值才钳制）
		IdleWeightPerHour  float64 `json:"idle_weight_per_hour"` // 闲置补偿：每小时未用 +0.5 权重
		IdleWeightMax      float64 `json:"idle_weight_max"`      // 闲置补偿封顶，默认 5.0
		// PreferExpiring 快过期积分加权开关，默认 true。开启且 expiring_soon 窗口内
		// 存在有效批次时，该账号选号权重 ×3（虚拟实例，见 pool 路由加权）；
		// 不按到期时间排序、与批次金额无关（issue #101 对齐实现口径）。
		// 关闭后完全不使用到期信息选号。
		PreferExpiring bool `json:"prefer_expiring"`
		// ExpiringSoon 快过期积分窗口（如 "168h"=7天）：签到/余额刷新时，到期时间在
		// 此窗口内的批次令账号命中上述 ×3 加权；窗口开大 → 命中账号变多、
		// 偏好被稀释。空/0 = 禁用该加权门槛。
		ExpiringSoon string `json:"expiring_soon"`
		// CostExploreInterval costTier 条件探索窗口（issue #136 方案 a′）：tier 0
		// 垄断层存在且 tier 1 有成员时，距上次探索 ≥ 窗口则本次 pick 生效层切
		// tier 1-only（探索=搭车改道，零新增上游请求；成功即毕业，失败走既有
		// 错误策略）。默认 "30m"（≤48 次/天/模型）；"0" 关停（完全回到现状行为）；
		// 空值回落默认。
		CostExploreInterval string `json:"cost_explore_interval"`
		// CreditFloor 积分保底：账号余额低于该值时，对实测收费模型（tier 2）不再
		// 参与选号——防止收费请求把余额打穿、连免费模型都 402 冷却到次日签到。
		// tier 0（免费）/ tier 1（无观测）不受限；签到回血越过 floor 自动恢复。
		// 默认 0 = 关闭；负值钳 0。
		CreditFloor int64 `json:"credit_floor"`

		// ModelFallback 模型降级路由表（misakano PR #52 同语义）：key = 请求模型
		// （裸名，如 "deepseek-v4.1-flash"），value = 6004 模型级限流时改用的等价
		// 模型。只对 6004 生效；降级是「同账号换模型」，冷却记在原模型名下；降级
		// 不写持久状态，冷却到期自动回原模型。空/缺省 = 不降级。热生效。
		ModelFallback map[string]string `json:"model_fallback"`

		// —— 每日限额护栏（v1.17.0 ⑤，hub 同语义精简版；计数按 CST 日键跨日自动清零）——
		// DailyTokenLimit 单号当日 token 总量上限：达限该号当日不接单（0 = 关闭）。
		// DailyCreditLimit 单号当日积分消耗上限：达限该号当日只接免费模型（0 = 关闭）。
		// ModelDailyTokenLimit 单号单模型当日 token 上限：达限只拦该模型（0 = 关闭）。
		// 三条均按本地实测请求记账（RecordDailyUsage），面板配置页热生效。
		DailyTokenLimit      int64 `json:"daily_token_limit"`
		DailyCreditLimit     int64 `json:"daily_credit_limit"`
		ModelDailyTokenLimit int64 `json:"model_daily_token_limit"`
	} `json:"pool"`

	SessionSticky struct {
		Enabled    bool   `json:"enabled"`     // 默认 true
		TTL        string `json:"ttl"`         // 会话绑定 TTL，默认 "30m"
		GCInterval string `json:"gc_interval"` // 会话 GC 周期，默认 "5m"
	} `json:"session_sticky"`

	// Auths 凭证目录策略（M4）。strict_lease=true（默认）：启动时检测到异机新鲜
	// 租约即拒绝启动（RT 双花会连坐吊销整条令牌链）；false 降级 WARN 放行（逃生门）。
	// 同机租约（残留/双进程）只 WARN 不阻断，由 M6 轮换审计兜底。重启生效。
	Auths struct {
		StrictLease bool `json:"strict_lease"`
	} `json:"auths"`

	// Notify 批量判死告警（M2，internal/alert）。webhook_url 空 = 仅面板横幅不外发；
	// 阈值/窗口/冷却 <=0 由 alert.SetConfig 归一为默认（3 / 10m / 30m）。热生效。
	Notify struct {
		WebhookURL        string `json:"webhook_url"`              // 通用 JSON POST（飞书/Bark/企微等）
		MassKillAccounts  int    `json:"mass_kill_accounts"`       // 窗口内判死 distinct uid 阈值，默认 3
		MassKillWindowMin int    `json:"mass_kill_window_minutes"` // 判死窗口分钟数，默认 10
		CooldownMin       int    `json:"cooldown_minutes"`         // webhook 外发冷却分钟数，默认 30
	} `json:"notify"`

	// 解析后
	SoftRateDur time.Duration `json:"-"`
	// RestrictionHoldDur 11140 风控连坐全池暂停时长（由 upstream.restriction_hold_seconds
	// 解析）。0 语义在 handler 侧是「关闭全池暂停」；缺省（未配该键）由 normalize 填 1800s。
	RestrictionHoldDur     time.Duration `json:"-"`
	SoftRateMaxDur         time.Duration `json:"-"`
	BreakerCooldownDur     time.Duration `json:"-"`
	BreakerCooldownMaxD    time.Duration `json:"-"`
	DegradeCooldownDur     time.Duration `json:"-"`
	DegradeCooldownMaxD    time.Duration `json:"-"`
	SessionTTL             time.Duration `json:"-"`
	SessionGCInterval      time.Duration `json:"-"`
	BalanceRefreshInterval time.Duration `json:"-"` // 0 = 不启动（enabled=false）
	ExpiringSoonDur        time.Duration `json:"-"`
	// CostExploreIntervalDur 解析后的 costTier 探索窗口（issue #136）；0 = 关停。
	CostExploreIntervalDur time.Duration `json:"-"`
	// ServerReadTimeoutDur 解析后的入站请求读取上限（issue #100）；0 = 不限制。
	ServerReadTimeoutDur time.Duration `json:"-"`
	// ServerMaxBodyBytes 解析后的入站请求体上限（server.max_body_mb）；0 = 不限制。
	ServerMaxBodyBytes int64 `json:"-"`
	// ServerRateLimitRPS / ServerRateLimitBurst 解析后的入站限流参数
	// （server.rate_limit_rps / rate_limit_burst）；rps=0 表示不启用限流。
	ServerRateLimitRPS   float64 `json:"-"`
	ServerRateLimitBurst int     `json:"-"`
}

// Default 默认配置。
func Default() *Config {
	c := &Config{
		Listen:    ":7863",
		APIKey:    "",
		AuthDir:   "./auths",
		StateFile: "./data/state.json",
	}
	c.Cooldown.SoftRate = "600s"
	c.Cooldown.SoftRateMax = "2h"
	c.Server.ReadTimeout = "300s"
	c.Panel.PackageDetailLimit = 5
	c.Logging.RequestArchiveEnabled = true
	c.Logging.RequestRetentionDays = 7
	c.Logging.RequestArchiveMaxMB = 100
	// auths.strict_lease 缺省 true（同 Schedule 开关逻辑：键缺席保留默认，显式 false 才关）。
	c.Auths.StrictLease = true
	// 积分保底默认 150（1.17.1 起：A 机验证值——每号永远留够免费模型额度，防收费
	// 模型打穿后 402 硬冷却连免费都不可用；显式 0 可回退关闭）。
	c.Pool.CreditFloor = 150
	// 批量判死告警缺省值（webhook_url 缺省空 = 仅横幅；数值 <=0 由 alert.SetConfig 归一，
	// 这里显式写默认便于配置页展示与文档对齐）。
	c.Notify.MassKillAccounts = 3
	c.Notify.MassKillWindowMin = 10
	c.Notify.CooldownMin = 30
	// 回收站 / 定时备份缺省值（见字段注释）。
	c.Trash.RetentionDays = 30
	c.Backup.Enabled = true
	c.Backup.Hour = 3
	c.Backup.Keep = 7
	// 服务端 web_search 缺省值（见字段注释）。
	c.Search.Enabled = true
	c.Search.MaxResults = 5
	c.Search.TimeoutSeconds = 10
	// 缺省 true 靠显式赋值实现（同 Schedule 开关）：JSON 里键缺席时字段保留此值，
	// 只有显式 false 才关闭来源记录。
	c.Logging.RequestClientInfo = true
	c.Schedule.CheckinHours = []int{9, 21}
	c.Schedule.TravelHours = []int{9, 21}
	c.Schedule.ActivityHours = []int{10}
	c.Schedule.KeepaliveHours = []int{22}
	c.Schedule.BlackcatHours = []int{23}
	c.Schedule.GrowthHours = []int{1}
	// 开关「缺省 true」靠这几行实现：Load 先取 Default() 再 json.Unmarshal 覆盖，
	// 键缺席（或为 null）时字段原样保留 true，只有显式 false 才关。
	c.Schedule.CheckinEnabled = true
	c.Schedule.GrowthEnabled = true
	c.Schedule.TravelEnabled = true
	c.Schedule.ActivityEnabled = true
	c.Schedule.KeepaliveEnabled = true
	c.Schedule.BlackcatEnabled = true
	c.Schedule.BalanceRefreshEnabled = true
	// 余额刷新默认 10 分钟（1.17.1 起：A 机验证值——小时级趋势粒度下 5 分钟过度，
	// 上游可见调用频率减半；显式 5 可回退）。
	c.Schedule.BalanceRefreshMinutes = 10
	// M5 抖动默认 20 分钟（0 = 关闭齐射）；M7 保活默认 smart（1.17.1 起：RT 恒 60 天
	// 滚动，每日全量强刷 ≈97% 冗余且构成齐射特征——A 机生产验证值固化为出厂默认；
	// 显式 "daily" 可回退旧行为）；M8 探活默认关闭（probe_dead_hours 空）。
	c.Schedule.JitterMinutes = 20
	c.Schedule.KeepaliveMode = "smart"
	c.Schedule.SmartKeepaliveDays = 14
	c.Upstream.TimeoutSeconds = 120
	// 11140 风控连坐全池暂停 30 分钟（显式配 0 可关闭，见 normalize）。
	c.Upstream.RestrictionHoldSeconds = 1800
	// HeaderTimeoutSeconds/IdleTimeoutSeconds 默认 0（未设置态），回落见 normalize()。
	c.Upstream.HeaderTimeoutSeconds = 0
	c.Upstream.IdleTimeoutSeconds = 0
	// Global.Enabled 缺省 true（纯 CN 行为不变：CN 账号恒判 cn，global base 不被使用）；
	// ChatBase/BillingBase 缺省空（回落内置默认）。
	c.Global.Enabled = true
	c.Features.SanitizeBlacklistFingerprints = true
	c.Prompt.Mode = "passthrough" // 缺省 passthrough：透传客户端原始 system（对齐上游；custom 由用户显式选择）
	c.Pool.MaxInFlight = 3
	// MaxInFlightGlobal 缺省 2：global 域 WAF 风控更紧，压低单号并发（WAF 403 修复
	// P1-1）；0/负数 normalize 回落默认（与 max_in_flight 的 0=不限语义不同，分档键
	// 的 0 没有合理语义，回退分档默认最稳）。
	c.Pool.MaxInFlightGlobal = 2
	c.Pool.BreakerThreshold = 3
	c.Pool.BreakerCooldown = "30m"
	c.Pool.BreakerCooldownMax = "6h"
	c.Pool.DegradeThreshold = 5
	c.Pool.DegradeCooldown = "10m"
	c.Pool.DegradeCooldownMax = "2h"
	c.Pool.IdleWeightPerHour = 0.5
	c.Pool.IdleWeightMax = 5.0
	c.Pool.PreferExpiring = true
	c.Pool.ExpiringSoon = "168h" // 快过期窗口默认 7 天：官方活动奖励积分多在两周内过期
	// costTier 探索默认 30m（issue #136：垄断破除 + 搭车改道零新增请求）；"0" 关停。
	c.Pool.CostExploreInterval = "30m"
	c.SessionSticky.Enabled = true
	c.SessionSticky.TTL = "30m"
	c.SessionSticky.GCInterval = "5m"
	return c
}

// Load 从文件读，再用 WB2A_* env 覆盖。
func Load(path string) (*Config, error) {
	c := Default()
	if path != "" {
		// 目录检查：Docker bind mount 在宿主机文件缺失时会静默创建同名目录，
		// 直接 ReadFile 会报 "Incorrect function" 之类晦涩错误，这里给出可操作提示。
		if st, statErr := os.Stat(path); statErr == nil && st.IsDir() {
			return nil, fmt.Errorf("config %s 是目录而非文件——"+
				"Docker 部署时若宿主机缺少 config.json，bind mount 会创建同名目录。"+
				"请先 `cp config.example.json config.json` 或删除该目录（程序会自动生成配置）", path)
		}
		// safefile：正文坏（掉电留下全 0 / 半截）时回退 config.json.bak，
		// 两边都坏才报错——不再让「配置损坏」直接变成起不来。
		raw, err := safefile.Read(path, nil)
		if err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
		if _, err := ParseConfigInto(raw, c); err != nil {
			return nil, err
		}
	}
	applyEnv(c)
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return c, nil
}

// ParseConfigInto 把 JSON 覆盖到 c 上并 normalize（不做 env、不读文件）。
// 面板保存配置走这条路径：与 Load 完全同一套解析/校验逻辑，避免两处漂移。
func ParseConfigInto(raw []byte, c *Config) (*Config, error) {
	if err := json.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return c, nil
}

// ParseConfig 基于默认值解析一段配置 JSON（等价于 Load 的文件分支，但不读环境变量）。
func ParseConfig(raw []byte) (*Config, error) {
	return ParseConfigInto(raw, Default())
}

// WriteDefault 在 path 落一份推荐配置（首次运行自动生成，双击即开免手工复制样例）。
// 值取自 Default()（含超时/熔断/签到排程等推荐值），api_key 用 crypto/rand 随机生成：
// 安全默认优于示例占位符（listen 绑定 0.0.0.0，空 key 会把网关裸暴露给局域网）。
// 返回生成的 key 供启动日志透出。已存在时经 O_EXCL 原子拒绝，绝不改写用户配置。
func WriteDefault(path string) (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("gen api_key: %w", err)
	}
	key := "sk-" + base64.RawURLEncoding.EncodeToString(raw)
	c := Default()
	c.APIKey = key
	_ = c.normalize() // Default() 全合法，normalize 仅补齐 header/idle 超时的展示值
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal config: %w", err)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("mkdir config dir: %w", err)
		}
	}
	// O_EXCL 原子拒绝覆盖：即使调用方漏判"不存在"，也绝不悄悄改写用户已有配置。
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(out); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	return key, nil
}

// weakAPIKeyReason 返回 api_key 判定为弱密钥的原因（"" = 强度可接受）。
// 空密钥不算弱（由 insecure_write_guard 兜底：非回环拒写）；样例值与过短值算弱——
// config.example.json 给出的 "test_key" 照抄后能完全旁路写守卫，是「有鉴权之名、
// 无鉴权之实」的典型暴露面。
func weakAPIKeyReason(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if k == "test_key" {
		return "等于样例值 test_key（config.example.json 的占位值）"
	}
	if len(k) < 12 {
		return fmt.Sprintf("长度 %d 不足 12 字符", len(k))
	}
	return ""
}

// checkAPIKeyStrength 启动时校验 api_key 强度，返回需要终止启动的错误：
//   - 回环监听 + 弱密钥 → nil（此处 WARN，本地自用无暴露风险，不破坏现状）；
//   - 非回环监听 + 弱密钥 → 错误（弱密钥旁路写守卫 ≈ 暴露面上无鉴权），
//     WB2A_ALLOW_WEAK_KEY=1 显式豁免（内网信任环境自担风险）。
func checkAPIKeyStrength(listen, apiKey string) error {
	reason := weakAPIKeyReason(apiKey)
	if reason == "" {
		return nil
	}
	if listenIsLoopback(listen) {
		logx.Warnf("api_key 弱（%s）：当前为回环监听仅本地自用不受影响，暴露面放开前请换强密钥（≥12 字符随机串）", reason)
		return nil
	}
	if os.Getenv("WB2A_ALLOW_WEAK_KEY") == "1" {
		logx.Warnf("api_key 弱（%s）：WB2A_ALLOW_WEAK_KEY=1 已显式豁免，风险自担", reason)
		return nil
	}
	return fmt.Errorf("api_key 弱（%s）且监听 %s 非回环：弱密钥会完全旁路 insecure_write_guard（有鉴权之名、无鉴权之实）。请设置强 api_key（≥12 字符随机串）、或将 listen 改为 127.0.0.1 回环；确需豁免请设 WB2A_ALLOW_WEAK_KEY=1", reason, listen)
}

func applyEnv(c *Config) {
	if v := os.Getenv("WB2A_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := os.Getenv("WB2A_API_KEY"); v != "" {
		c.APIKey = v
	}
	if v := os.Getenv("WB2A_AUTH_DIR"); v != "" {
		c.AuthDir = v
	}
	if v := os.Getenv("WB2A_SECRET_KEY"); v != "" {
		c.SecretKey = v
	}
	if v := os.Getenv("WB2A_STATE_FILE"); v != "" {
		c.StateFile = v
	}
	if v := os.Getenv("WB2A_SOFT_RATE"); v != "" {
		c.Cooldown.SoftRate = v
	}
	if v := os.Getenv("WB2A_SOFT_RATE_MAX"); v != "" {
		c.Cooldown.SoftRateMax = v
	}
	if v := os.Getenv("WB2A_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Upstream.TimeoutSeconds = n
		}
	}
	if v := os.Getenv("WB2A_HEADER_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Upstream.HeaderTimeoutSeconds = n
		}
	}
	if v := os.Getenv("WB2A_IDLE_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Upstream.IdleTimeoutSeconds = n
		}
	}
	if v := os.Getenv("WB2A_USER_AGENT"); v != "" {
		c.Upstream.UserAgent = v
	}
	if v := os.Getenv("WB2A_CLIENT_VERSION"); v != "" {
		c.Upstream.ClientVersion = v
	}
	if v := os.Getenv("WB2A_CLI_VERSION"); v != "" {
		c.Upstream.CliVersion = v
	}
	if v := os.Getenv("WB2A_CLIENT_NAME"); v != "" {
		c.Upstream.ClientName = v
	}
	if v := os.Getenv("WB2A_DEVICE_TOKEN"); v != "" {
		c.Upstream.DeviceToken = v
	}
	if v := os.Getenv("WB2A_DEVICE_TOKEN_FILE"); v != "" {
		c.Upstream.DeviceTokenFile = v
	}
	if v := os.Getenv("WB2A_DUMP_UPSTREAM"); v != "" {
		c.Upstream.DumpDir = v
	}
	if v := os.Getenv("WB2A_PASSTHROUGH_IP"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Upstream.PassthroughIP = b
		}
	}
	if v := os.Getenv("WB2A_SANITIZE_FINGERPRINTS"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Features.SanitizeBlacklistFingerprints = b
		}
	}
	if v := os.Getenv("WB2A_PROMPT_MODE"); v != "" {
		c.Prompt.Mode = v
	}
	if v := os.Getenv("WB2A_PROMPT_FILE"); v != "" {
		c.Prompt.File = v
	}
	if v := os.Getenv("WB2A_EXPIRING_SOON"); v != "" {
		c.Pool.ExpiringSoon = v
	}
	if v := os.Getenv("WB2A_PREFER_EXPIRING"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Pool.PreferExpiring = b
		}
	}
}

func (c *Config) normalize() error {
	var err error
	if c.Panel.PackageDetailLimit <= 0 {
		c.Panel.PackageDetailLimit = 5
	}
	if c.Logging.RequestRetentionDays <= 0 {
		c.Logging.RequestRetentionDays = 7
	}
	if c.Logging.RequestArchiveMaxMB <= 0 {
		c.Logging.RequestArchiveMaxMB = 100
	}
	// 服务端 web_search：条数与超时钳制到有界区间（越界静默钳制——这是纯性能
	// 旋钮，不是安全开关；enabled=false 才是显式关闭）。
	if c.Search.MaxResults <= 0 {
		c.Search.MaxResults = 5
	}
	if c.Search.MaxResults > 10 {
		c.Search.MaxResults = 10
	}
	if c.Search.TimeoutSeconds <= 0 {
		c.Search.TimeoutSeconds = 10
	}
	if c.Search.TimeoutSeconds > 60 {
		c.Search.TimeoutSeconds = 60
	}
	// 入站读取上限（issue #100）：空值回落默认 300s；"0" 合法（不限制）；
	// 负值无语义，fail fast（静默钳 0 会把保护悄悄关掉）。
	if c.Server.ReadTimeout == "" {
		c.Server.ReadTimeout = "300s"
	}
	if c.ServerReadTimeoutDur, err = time.ParseDuration(c.Server.ReadTimeout); err != nil {
		return fmt.Errorf("server.read_timeout: %w", err)
	}
	if c.ServerReadTimeoutDur < 0 {
		return fmt.Errorf("server.read_timeout: 负时长 %q 无意义", c.Server.ReadTimeout)
	}
	// 请求体上限（server.max_body_mb）：0 = 不限制（缺省，与移除后的现状一致）；
	// 负数无语义，按 0 处理（等同于不限制，不报错——纯可选项，配错不至于起不来）。
	if c.Server.MaxBodyMB < 0 {
		c.Server.MaxBodyMB = 0
	}
	c.ServerMaxBodyBytes = int64(c.Server.MaxBodyMB) << 20
	// 入站限流（server.rate_limit_rps）：0 = 关闭（缺省）。负数按 0 处理，
	// 与 max_body_mb 同口径——纯可选项，配错不至于起不来。
	// burst 只做非负归一，<=0 的具体取值交给 server.NewRateLimiter（ceil(rps)，至少 1）。
	if c.Server.RateLimitRPS < 0 {
		c.Server.RateLimitRPS = 0
	}
	if c.Server.RateLimitBurst < 0 {
		c.Server.RateLimitBurst = 0
	}
	c.ServerRateLimitRPS = c.Server.RateLimitRPS
	c.ServerRateLimitBurst = c.Server.RateLimitBurst
	if c.SoftRateDur, err = time.ParseDuration(c.Cooldown.SoftRate); err != nil {
		return fmt.Errorf("cooldown.soft_rate: %w", err)
	}
	// 11140 风控连坐暂停时长。约定：缺省 1800s（由 Default() 写入）；显式配 0
	// 或负数 = 关闭全池暂停（handler 侧 hold<=0 即只保留「命中即停手不换号」）。
	// 因为是「显式 0 有意义」的键，这里不做 0→默认 的兜底——那会把用户的
	// 关闭意图吞掉。Default() 未覆盖的手工构造路径按 0 处理（安全侧：不暂停）。
	c.RestrictionHoldDur = time.Duration(c.Upstream.RestrictionHoldSeconds) * time.Second
	// 空值回落默认 2h（Default() 已置值；此兜底覆盖显式 "" 与 Default() 被绕过的场景）。
	if c.Cooldown.SoftRateMax == "" {
		c.Cooldown.SoftRateMax = "2h"
	}
	if c.SoftRateMaxDur, err = time.ParseDuration(c.Cooldown.SoftRateMax); err != nil {
		return fmt.Errorf("cooldown.soft_rate_max: %w", err)
	}
	if c.BreakerCooldownDur, err = time.ParseDuration(c.Pool.BreakerCooldown); err != nil {
		return fmt.Errorf("pool.breaker_cooldown: %w", err)
	}
	if c.BreakerCooldownMaxD, err = time.ParseDuration(c.Pool.BreakerCooldownMax); err != nil {
		return fmt.Errorf("pool.breaker_cooldown_max: %w", err)
	}
	if c.DegradeCooldownDur, err = time.ParseDuration(c.Pool.DegradeCooldown); err != nil {
		return fmt.Errorf("pool.degrade_cooldown: %w", err)
	}
	if c.DegradeCooldownMaxD, err = time.ParseDuration(c.Pool.DegradeCooldownMax); err != nil {
		return fmt.Errorf("pool.degrade_cooldown_max: %w", err)
	}
	if c.SessionTTL, err = time.ParseDuration(c.SessionSticky.TTL); err != nil {
		return fmt.Errorf("session_sticky.ttl: %w", err)
	}
	if c.SessionGCInterval, err = time.ParseDuration(c.SessionSticky.GCInterval); err != nil {
		return fmt.Errorf("session_sticky.gc_interval: %w", err)
	}
	// 快过期窗口：空 = 禁用（ExpiringSoonDur 0）；非空必须可解析（拼写错误 fail fast）。
	if c.Pool.ExpiringSoon != "" {
		if c.ExpiringSoonDur, err = time.ParseDuration(c.Pool.ExpiringSoon); err != nil {
			return fmt.Errorf("pool.expiring_soon: %w", err)
		}
	}
	if c.ExpiringSoonDur < 0 {
		c.ExpiringSoonDur = 0
		c.Pool.ExpiringSoon = "0"
	}
	// costTier 探索窗口（issue #136）：空值回落默认 30m（Default 已置；此兜底覆盖
	// 显式 ""）；"0" 是合法值（关停，完全回到现状行为），不回落；负值钳 0 同关停
	//（"−5m" 无合理语义）。
	if c.Pool.CostExploreInterval == "" {
		c.Pool.CostExploreInterval = "30m"
	}
	if c.CostExploreIntervalDur, err = time.ParseDuration(c.Pool.CostExploreInterval); err != nil {
		return fmt.Errorf("pool.cost_explore_interval: %w", err)
	}
	if c.CostExploreIntervalDur < 0 {
		c.CostExploreIntervalDur = 0
	}
	// 积分保底：负值钳 0（= 关闭）。0 是合法默认（关闭），无需空值回落。
	if c.Pool.CreditFloor < 0 {
		c.Pool.CreditFloor = 0
	}
	// 回收站保留天数：负值钳 0（= 永久保留）；0 本身是合法取值（永久）。
	if c.Trash.RetentionDays < 0 {
		c.Trash.RetentionDays = 0
	}
	// 备份整点：非法（负数/超 23）回落默认 3 点；Keep 负值钳 0（= 不轮转）。
	if c.Backup.Hour < 0 || c.Backup.Hour > 23 {
		c.Backup.Hour = 3
	}
	if c.Backup.Keep < 0 {
		c.Backup.Keep = 0
	}
	if c.Pool.BreakerThreshold <= 0 {
		c.Pool.BreakerThreshold = 3
	}
	// 连败降权参数缺省归一（非法/未设置回落默认，与 breaker_threshold 同风格）。
	if c.Pool.DegradeThreshold <= 0 {
		c.Pool.DegradeThreshold = 5
	}
	if c.Pool.DegradeCooldown == "" {
		c.Pool.DegradeCooldown = "10m"
	}
	if c.Pool.DegradeCooldownMax == "" {
		c.Pool.DegradeCooldownMax = "2h"
	}
	// global 在途分档：0/负数视为未设置回落默认 2（WAF 403 修复 P1-1）。
	if c.Pool.MaxInFlightGlobal <= 0 {
		c.Pool.MaxInFlightGlobal = 2
	}
	if c.Pool.IdleWeightPerHour <= 0 {
		c.Pool.IdleWeightPerHour = 0.5
	}
	if c.Pool.IdleWeightMax <= 0 {
		c.Pool.IdleWeightMax = 5.0
	}
	if c.Upstream.TimeoutSeconds <= 0 {
		c.Upstream.TimeoutSeconds = 120
	}
	// header 缺省回落 timeout（保"首字节前换号"既有语义）；idle 缺省走内置大值。
	// 任务书约定：0 一律视为"未设置"走默认，真正的"禁用"留待后续（避免歧义）。
	if c.Upstream.HeaderTimeoutSeconds <= 0 {
		c.Upstream.HeaderTimeoutSeconds = c.Upstream.TimeoutSeconds
	}
	if c.Upstream.IdleTimeoutSeconds <= 0 {
		c.Upstream.IdleTimeoutSeconds = 300
	}
	if !strings.HasPrefix(c.Listen, ":") && !strings.Contains(c.Listen, ":") {
		c.Listen = ":" + c.Listen
	}
	// 空数组与 null 反序列化后覆盖掉 Default() 的排程值（键缺席才保留），在此补齐。
	// 空 = 未配置 → 回落默认；「禁用」一律走 *_enabled=false，两者互不混淆。
	if len(c.Schedule.CheckinHours) == 0 {
		c.Schedule.CheckinHours = []int{9, 21}
	}
	if len(c.Schedule.TravelHours) == 0 {
		c.Schedule.TravelHours = []int{9, 21}
	}
	if len(c.Schedule.ActivityHours) == 0 {
		c.Schedule.ActivityHours = []int{10}
	}
	if len(c.Schedule.KeepaliveHours) == 0 {
		c.Schedule.KeepaliveHours = []int{22}
	}
	if len(c.Schedule.BlackcatHours) == 0 {
		c.Schedule.BlackcatHours = []int{23}
	}
	if len(c.Schedule.GrowthHours) == 0 {
		c.Schedule.GrowthHours = []int{1}
	}
	// model_fallback：剔除自指 / 空目标 / 空键条目（降级链路里自指会被 fallbackTo
	// 拦掉，这里在配置层就地清洗，避免脏键静默躺在配置里）。
	if len(c.Pool.ModelFallback) > 0 {
		clean := make(map[string]string, len(c.Pool.ModelFallback))
		for k, v := range c.Pool.ModelFallback {
			if k == "" || v == "" || k == v {
				continue
			}
			clean[k] = v
		}
		c.Pool.ModelFallback = clean
	}
	// M7 keepalive_mode 非法值回落出厂默认 smart（用户手写错别字不至于静默变成
	// 第三态；显式 "daily" 仍可回退旧行为）。
	if c.Schedule.KeepaliveMode != "daily" && c.Schedule.KeepaliveMode != "smart" {
		c.Schedule.KeepaliveMode = "smart"
	}
	if c.Schedule.SmartKeepaliveDays <= 0 {
		c.Schedule.SmartKeepaliveDays = 14
	}
	if c.Schedule.JitterMinutes < 0 {
		c.Schedule.JitterMinutes = 0
	}
	// 余额后台刷新：启用时 minutes<=0 回落默认 5；关闭时 interval 保持 0（不启动）。
	if c.Schedule.BalanceRefreshEnabled {
		if c.Schedule.BalanceRefreshMinutes <= 0 {
			c.Schedule.BalanceRefreshMinutes = 10
		}
		c.BalanceRefreshInterval = time.Duration(c.Schedule.BalanceRefreshMinutes) * time.Minute
	}
	if err := c.validateScheduleHours(); err != nil {
		return err
	}
	return c.normalizePrompt()
}

// normalizePrompt 校验 prompt.mode 并按 file 加载提示词文本（custom/append 模式）。
//
// mode 非法（非 passthrough/custom/append）启动报错，避免静默回落到某一分支；
// custom/append 模式下 file 非空但不可读 → 报错（fail fast），file 空 → 用内置默认
// （两模式共用同一加载路径，PromptText 均非空）。
// passthrough 模式不加载文本（透传客户端原始 system，文本在降级时用 prompt.Degraded）。
func (c *Config) normalizePrompt() error {
	switch m := strings.ToLower(strings.TrimSpace(c.Prompt.Mode)); m {
	case "", "passthrough":
		c.Prompt.Mode = "passthrough"
	case "custom":
		c.Prompt.Mode = "custom"
	case "append":
		c.Prompt.Mode = "append"
	default:
		return fmt.Errorf("prompt.mode: %q 不是合法值（passthrough / custom / append）", c.Prompt.Mode)
	}
	if c.Prompt.Mode == "custom" || c.Prompt.Mode == "append" {
		text, err := prompt.Load(c.Prompt.Mode, c.Prompt.File)
		if err != nil {
			return err
		}
		c.PromptText = text
	}
	return nil
}

// validateScheduleHours 校验排程小时落在 0-23。
//
// 为什么不用 `[-1]` 之类的哨兵值表意"禁用"：非法小时被静默吞掉时，用户以为关掉了签到，
// 实际可能被当成另一个整点照常执行；这里直接快速失败，并在错误信息里指向正确的开关
// （checkin_enabled / keepalive_enabled），避免用户靠猜哨兵值来配。
func (c *Config) validateScheduleHours() error {
	if err := checkHourRange("schedule.probe_dead_hours", "schedule.probe_dead_hours", c.Schedule.ProbeDeadHours); err != nil {
		return err
	}
	if err := checkHourRange("schedule.checkin_hours", "checkin_enabled", c.Schedule.CheckinHours); err != nil {
		return err
	}
	if err := checkHourRange("schedule.travel_hours", "travel_enabled", c.Schedule.TravelHours); err != nil {
		return err
	}
	if err := checkHourRange("schedule.activity_hours", "activity_enabled", c.Schedule.ActivityHours); err != nil {
		return err
	}
	if err := checkHourRange("schedule.keepalive_hours", "keepalive_enabled", c.Schedule.KeepaliveHours); err != nil {
		return err
	}
	if err := checkHourRange("schedule.blackcat_hours", "blackcat_enabled", c.Schedule.BlackcatHours); err != nil {
		return err
	}
	return checkHourRange("schedule.growth_hours", "growth_enabled", c.Schedule.GrowthHours)
}

func checkHourRange(field, switchKey string, hours []int) error {
	for _, h := range hours {
		if h < 0 || h > 23 {
			return fmt.Errorf("%s: %d 不是合法小时（0-23）；如要关闭该任务请设 schedule.%s=false", field, h, switchKey)
		}
	}
	return nil
}
