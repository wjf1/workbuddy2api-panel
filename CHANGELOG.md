# 更新日志（CHANGELOG）

本仓库从 `1.13.0-panel` 起维护本变更日志；更早版本的历史请查阅 Git tag（`v1.9.2` 及以前）与提交记录。

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本（`<主>.<次>.<修订>-panel` 后缀表示 fork 面板增强分支）。

## [1.27.0-panel] - 2026-12-05
### 新增

- **「不可续期」（`renew_dead`）状态建模与 access token 倒计时**。
  背景：2026-12-05 本机 13 个 cn 域账号中 3 个被上游批量吊销 refresh token
  （`12153 invalid_grant: refresh token revoked`），但 JWT 里的 AT 仍标 25 天后过期。
  此前本仓只有 `session_dead_fails` 连续计数（满 3 次禁用），面板无法区分
  「还剩 15 天但已经救不回来」与「还剩 15 天且能自动续」——这两种情况的运维决策
  完全相反。参照上游 `misakano7545/workbuddy2api-panel` issue #296 的结论
  （cn 域事件型批量清 session，AT 靠无状态验签多活一段时间，且可能被边缘提前 401）。

  - `pool.Status` 新增 `renew_dead` 与 `access_expires`；`internal/pool/state.go`
    新增 `MarkRenewDead(uid, expiresAt)`，**仅在 AT 确实未过期时置位**——已过期
    属禁用路径语义，不在这里造一个假倒计时。
  - 三个判死点接入（与上游同口径）：余额刷新 `balance_401.go`、周期保活
    `scheduler.keepaliveOne`、请求内刷新 `handler_chat.go`。
  - `ClearSessionDead` 同时清 `renew_dead`：refresh 通了即证明上游重新认这条
    RT，结论作废（重登后的号不会挂着假警报）。
  - 持久化到 `state.json`（`renew_dead` / `access_expires`），恢复时按
    `access_expires` 惰性清洗——停机期间 AT 已到期的标记不复活。
  - 面板账号行状态列下方新增第二行小字「不可续期 · 剩余 N 天」（warn 色，
    与已死待重登的 bad 色区分），tooltip 说明倒计时是**上界**而非承诺。

### 修复

- **手动「全部保活」此前跳过禁用号，与注释「运维兜底全量强制」矛盾**。
  `Scheduler.RunKeepaliveNow` 复用 `include_disabled_in_tasks`（默认 false），
  导致点「全部保活」也救不回已判死号——运维失去「当场问一次上游到底认不认」
  的唯一通道（上游 issue #296 同款缺陷，已在其 `232433d3d` 修复）。
  现手动入口无条件遍历全部账号（含禁用），排程路径仍尊重
  `include_disabled_in_tasks` 以控制请求量成本。
- `internal/auth` 新增 `AccessTokenExpiresAt()` 加锁访问器（`ExpiresAt` 在
  `a.mu` 内被 refresh 改写，不可直读字段）。

### 变更

- 出厂默认 `schedule.smart_keepalive_days` 仍为 14（未改默认值，避免影响存量
  部署）；本机生产配置调至 25。理由：AT 寿命约 28 天，阈值 14 意味着 RT 在
  前半程完全不被刷新（上游 issue #296 验证的「新号前 21 天裸奔」结构性盲区）。

## [1.26.0-panel] - 2026-12-05
### 新增

- **面板交互动效七项（视图切换 / 弹窗入场 / Toast 入退场 / 账号行入场 stagger / KPI 变化脉冲 / 导航指示条 / 按钮按压），纯 CSS 实现**。
  背景：面板此前全站仅 7 处 `transition`、2 个 `@keyframes`（状态脉冲点 `qpulse`、加载省略号
  `blink`），视图切换、弹窗、Toast、账号行、KPI 全部是瞬时跳变——功能与设计令牌体系
  （6 档字号、双主题、对比度实测、tabular-nums）已相当成熟，唯独动效层缺失，观感偏"后台
  管理模板"。同类对比：Linear / Vercel 用 View Transitions + stagger；Grafana / Datadog
  （最该参照的数据密集型）克制——图表过渡、Toast 滑入；同赛道 OneAPI / NewAPI 普遍
  Bootstrap 默认 hover，比本面板更弱。结论：动效是当前性价比最高的升级项。

  技术选型受 CSP 硬约束：`default-src 'none'; script-src 'self'` 禁止任何外部脚本，
  GSAP / Motion / Lenis 等库一律无法引入（CDN 会被浏览器直接拦截），且 `security_test.go`
  有专门断言禁止 `unsafe-inline`，不宜为动效放宽策略。实测确认三条可用路径：CSS
  `@keyframes`（`style-src` 含 `unsafe-inline`，可用）、Web Animations API、View Transitions
  API。最终采用**零依赖方案**——纯 CSS `@keyframes` + 既有 `prefers-reduced-motion` 兜底，
  不引入任何库、不动 CSP、不增加请求体积。

  七项动效的具体取舍：
  - **视图切换**（`viewIn`）：`.view:not([hidden])` 淡入 + 4px 上移，160ms。刻意不用 View
    Transitions API——`.view[hidden]` 靠 `display` 切换，加 `view-transition-name` 会与 SPA
    的 hash 路由互相干扰（浏览器把整页当导航快照，侧栏与顶栏被一起淡入淡出，而它们在切换
    中并不变化）。位移取 4px 而非 8~12px：数据密集面板位移越大越像营销页。
  - **弹窗入场**（`veilIn` / `dlgIn`）：遮罩淡入 + 弹窗 `scale(.96)` + 6px 上移，180ms。
    **只做入场不做退场**——退场需"先跑动画、结束后再 `display:none`"，而带清理逻辑的弹窗
    （定时器 / 轮询 / 选中态）都在 `hideVeil` 之外收尾，延迟隐藏会让清理时机与可见状态错位
    （弹窗还在屏上、轮询已停）。缩放起点取 .96 而非 .9：后者在 560px 宽弹窗上是 56px 尺寸
    差，明显像"砸下来"。
  - **Toast 入退场**（`tstIn` / `tstOut`）：右侧滑入 12px / 220ms，退场加 `.out` 类淡出后再
    移除。退场分两步是必要的——直接 `remove()` 会瞬间抽掉 flex 高度、下方 Toast 跳位。
    新增 `tstDismiss(el)` 统一 `toast()` 与 `toastAction()` 两条路径，并对重复调用做了幂等
    保护（已带 `.out` 直接返回），避免点击"撤销"与超时撞车时二次移除。
  - **账号行入场 stagger**（`accRowIn`）：淡入 + 6px 上移，180ms，逐行错开 24ms、延迟上限封
    240ms。**关键设计是 `.enter` 类作为开关而非装饰**——5 秒轮询与筛选走同一条 `innerHTML`
    整体重绘路径，`quiet` 参数只控制错误提示与 `pollPaused` 闸门、不区分"首次"，所以不能拿它
    判断。新增模块级 `accRowsShown` 标记：仅首次渲染（或空表→有数据）时加 `.enter`，轮询与
    筛选重绘一律不加——否则整张表会每 5 秒重播一遍入场。空表不置标记，保证之后首次出现账号
    时仍会入场。动画挂在 `td` 而非 `tr` 上：本表已有"行内伪元素会被当匿名单元格"的已知坑
    （见 `td.mark` 注释），只动 `td` 更稳。延迟封顶的理由：账号池可能有几十行，线性累加会让
    最后一行晚到半秒以上、反而像卡顿。
  - **KPI 数值变化脉冲**（`statPulse`）：600ms `filter: brightness` 脉冲。**刻意不做逐帧数字
    滚动**——这些数字由 5 秒轮询刷新，逐帧滚动会让几个数字每 5 秒同时乱跳一次，是噪音不是
    动感。新增 `setStat(id, val)` 统一赋值：仅在值真正变化时触发，首帧（初始 `-`）不触发
    （那是页面加载、不是"数据变了"）；触发前 `remove` 类 + 强制回流（`void el.offsetWidth`），
    否则同名 animation 不会重播。
  - **导航激活指示条**（`.nav a::before`）：左侧 2px 竖条，激活时展开到自身高度 60%，200ms。
    **刻意不做"跨项滑动"的独立指示器元素**——那需要 JS 逐次测量各项位置并绝对定位，而导航在
    ≤944px 会变成横向滚动条，测量方案要在两套布局下分别维护。竖条从中心展开同样给出"指示器
    落在这项上"的读法，且纯 CSS、无 JS 状态。顺带给 `.nav a` 补上 `transition: background
    .15s, color .15s`（原先激活态背景与文字色是瞬切）。窄屏（≤944px）下竖条会挤在横向排列的
    各项之间、与圆角背景打架，改为底部 2px 横条（导航条固定 46px 高，横条贴底不占内容区）。
  - **按钮按压反馈**：`button:active:not(:disabled)` 做 `scale(.97)`，80ms 档（瞬时反馈）。只缩
    放不位移——位移会让按钮在按下瞬间离开指针、松开时弹回，读起来像"按钮跑了"；缩放是原地
    响应。只挂 `:active` 不挂 hover：hover 是"可点"提示，按下才是"已收到"。`transform` 必须进
    `button` 的 transition 列表，否则按下瞬切、松开无回弹。

  无障碍与回归风险：既有的 `prefers-reduced-motion` 规则（`* { animation: none !important }`）
  已覆盖全部七个新 keyframes，无需额外规则。**Toast 移除刻意用 `setTimeout` 而非
  `animationend`**——reduced-motion 下 `animation` 为 `none`、`animationend` 永不触发，依赖它
  会让 Toast 在无动画偏好的用户屏幕上永久堆积（已实测复现并规避）。

  未做（刻意）：**轮询行级变化高亮**——需跨轮询比对每个账号的状态变化并复用 DOM 节点，而当前
  是 `innerHTML` 全量重建、账号行含复选框与多个交互按钮（点击靠 `#accBody` 事件委托 +
  `accSnap`/`accRestore` 焦点保持）。改动会触及行渲染核心，风险高于收益；KPI 脉冲已覆盖
  "数据变了"的提示需求。

  验证：`go test ./internal/panel/` 全绿（含 `TestIndexHTMLUniqueIDs` id 唯一性、
  `TestIndexHTMLNoInlineScript` CSP 内联脚本、`TestAppJSSyntax`、`TestAppJSTopLevelSmoke`
  七视图顶层求值）、`gofmt -l` 空。真实浏览器走查（7864 临时实例，页面版本实测
  `v1.25.0-panel`，未触碰线上 7863）：7 个 keyframes 与 `tstDismiss` / `setStat` /
  `accRowsShown` 全部就位；真实点击导航切换视图（`viewIn` 生效、祖先链 `.shell` 校验、7 项中
  唯一激活项、指示条 22.6px / 未激活 0px、标题同步）；真实输入 api_key 进入面板（`veilIn` /
  `dlgIn` 生效、`dlg.closest('.veil')` 校验）；`toast()` 与 `toastAction()` 两条路径入场
  `tstIn` / 退场 `tstOut` / 移除全链路正常；首次渲染 5 行时 `enter` 生效、`--row-i` 0~4、延迟
  实测 0/24/48/72/96ms、`td` 载体 `accRowIn` 命中、`closest('#accBody')` 祖先链通过；模拟轮询
  二次渲染 `enter` 移除、`animation: none`；`setStat` 四态（首帧不脉冲 / 值不变不脉冲 / 值变化
  脉冲 / 连续变化可重复触发）全通过；`animation: none` 模拟 reduced-motion 下 Toast 仍被正常
  移除不堆积；窄屏 900px 下导航 `flex-direction: row`、指示条自动变为底部 2px 横条（宽 59px、
  `bottom: 0`、圆角 `2px 2px 0 0`、导航高 46px）。


- **一键接入 Agent（对标 magpie 的 Agents 页）**：面板「模型能力」页新增入口，把网关模型目录
  一键接到本机 AI Agent 的配置文件里，不用逐个手输。首批支持 5 个 agent，各自只改必要的键，
  注释 / 键序 / 缩进原样保留，写前自动留带时间戳的备份、可一键还原：
  Claude Code（`~/.claude/settings.json` 的 `env` 块）、Codex（`~/.codex/config.toml` 的
  `model` / `model_provider` / `[model_providers.wb2api]`）、ZCode
  （`~/.zcode/v2/provider_config.json` 的 `providerRules` upsert + `providerOrder` 置顶）、
  OpenCode（`~/.config/opencode/opencode.json(c)` 的 `provider.wb2api` + `model`）、
  WorkBuddy（`~/.workbuddy/models.json` 顶层数组按 `id` upsert）。
  两档能力：配置片段（任何访问方式可用，复制即可）与直接写入（仅本机回环请求可用）。
  新增 `internal/agentwire` 包（JSON/JSONC 与 TOML 的保格式改写器 + 5 个 adapter + 编排层）
  与 6 个面板接口（`GET /panel/api/agents`、`POST …/snippet`、`…/preview`、`…/apply`、
  `GET …/backups`、`POST …/restore`）。24 例新增测试（保格式改写 / adapter 幂等与保留原键 /
  回环门禁与远程降级 / 前端结构与 id 唯一性），并经真实浏览器点击走查（25 项）。

### 安全

- **写入 agent 配置仅对本机回环请求开放**：`preview` / `apply` / `backups` / `restore`
  一律先判 `RemoteAddr` 是否回环，非回环返回 403（`reason: non_loopback`），前端自动降级为
  片段复制并说明原因。判定只看 TCP 远端地址、**不看 `X-Forwarded-For`**（可伪造，拿它当授权
  依据等于无门禁）。原因：这些接口能读写本机 agent 的配置文件（含 api_key 明文），而网关常被
  绑在 `0.0.0.0` / docker 端口映射上暴露给局域网——即使有 Bearer 鉴权，key 也可能经日志、
  截图、浏览器 localStorage 泄露。语义与既有 `insecure_write_guard`「回环自用零配置」一致。
  还原接口另校验备份路径必须属于该 agent 自己的候选文件（拒绝任意外部路径）。

### 修复

- **doctor 版本号分叉**：`cmd/doctor` 的 `appVersion` 停在 `1.22.0-panel`，而服务端早已
  `1.25.0-panel`——`doctor -json` 报的 `version` 字段是假的，排查「跑的哪一版」时比不报
  更误导（2026-12-04 本地版本核对时发现）。改为与 `cmd/server/main.go` 同值
  `1.25.0-panel`（1.26.0 起两侧同步升为 `1.26.0-panel`），并新增
  `TestAppVersionMatchesServer` 钉住不变量：真源仍是
  `cmd/server/main.go` 的常量（CI 也从那里 grep 版本号），发版只改一处，漏改 doctor
  就在 CI 里红。红-绿反证已验（改成错版本号 → 用例 FAIL；改回 → PASS）。

## [1.25.0-panel] - 2026-12-02

### 新增

- **TTFT 三段分解（`own_ms` / `retried_ms` / `upstream_ms`）**：请求归档新增三个字段，
  三者相加 ≈ `ttfb_ms`。`own_ms` = 请求进入 → 第一次打上游（解析/选号/限流/租约）；
  `retried_ms` = 轮转累计等待（失败换号的退避 + 上游往返）；`upstream_ms` = 最后一次
  上游往返直到首帧。目的：TTFT 慢时一眼区分「网关自己慢」「上游慢」「轮转烧掉了时间」。
  参照 magpie `usage.Record` 的 own_ms/retried_ms 分解。0 值 `omitempty` 省略，
  旧归档读端与体积不受影响。6 例测试（分解数学 / 无轮转 / 负值钳零 / 无上游尝试 / JSON 契约）。
- **auths 凭据可选加密（AES-256-GCM）**：配置 `secret_key`（或 env `WB2A_SECRET_KEY`）
  后，`auths/*.json` 以信封 `{"enc":"aes-256-gcm","nonce":…,"data":…}` 落盘，不再含任何
  明文 accessToken / refreshToken / device_token。任意长度密钥内部 SHA-256 派生 32 字节。
  落点 `internal/auth/crypto.go`；`Parse` 探测信封自动解密，因此 `LoadDir` / `doctor` /
  `credit` 三个 CLI 全部零改动。
  **存量迁移**：启用加密后 `LoadDir` 把明文文件立即重写为加密，并删除明文 `.bak`
  （`safefile.WriteKeep` 每次写前会留上一份，不清理的话 token 仍以明文躺在盘上）。
  **错误提示**：无密钥 / 密钥不匹配时给出明确指引（配置 `secret_key` 后重启），
  不再是误导性的「不是合法 JSON」。
  不配 `secret_key` 则保持明文——`auths/*.json` 是插件可读契约，既有部署零回归。
  9 例测试（往返 / 明文兼容 / 无密钥 / 错密钥 / 混合目录 / 迁移 + .bak 清理 / 开关 / 派生）。
- **静态资源内容指纹缓存**（参照 yetone/magpie 的 `revalidated` 中间件，
  落点 `internal/panel/index_assets.go`）：`index.html` 始终 `no-cache`，其中的
  `logic.js` / `app.js` 引用注入 `?v=<sha256 前 6 字节>`；带匹配指纹的请求回
  `Cache-Control: public, max-age=31536000, immutable`，无指纹走 ETag 协商（`304`），
  过期指纹强制回 `no-cache`（内容已变的资源绝不允许长期缓存）。`index.go` 原注释
  里「半新半旧界面 → logic.js 缺函数 → 白屏」的风险由此根除：内容一变 hash 就变，
  URL 随之变化。回归测试 `TestAssetFingerprintCache` / `TestVersionedIndexInjectsBothScripts`；
  门禁 `TestIndexReferencesExternalScript` / `TestIndexLoadsLogicBeforeApp` 的断言改为
  匹配带指纹形式（意图不变）。
- **`internal/testenv` 测试禁网沙箱**（参照 magpie 的 `internal/testenv`，只取本仓库
  需要的部分）：`TestMain` 里写 `testenv.Main(m.Run)`，之后 `http.DefaultClient` 只能
  连本机（`127.0.0.0/8`、`::1`、`localhost`），其它目标在 DNS 解析前被拦并带
  `[testenv]` 前缀。本仓库测试里 30 余处 `copilot.tencent.com` / `workbuddy.ai` 等
  真实域名全是 httptest 假上游的 URL 字符串——沙箱保证它们永远打不到真实接口。
  已接入 `server` / `upstream` / `panel` 三包，全绿（证明现有测试确实没出网）。
  本仓库数据目录全走 config、不读 HOME / APPDATA，故不做 magpie 那样的用户目录重定向。
- `LESSONS.md`：踩坑记录三段式（规则 → 证据 → `Seen N×`），素材来自 `HANDOFF.md` §6
  的 27 条，按「Agent 能否直接违反」分六章重组；重复 3 天以上的晋升到
  `docs/code-standards.md`（表格：规则 | 评审者看什么，五张表）。`AGENTS.md` 瘦身为
  索引，修正过时的版本号 `v1.23.1`。
- **`mk()` DOM 工厂与 `innerHTML` 棘轮守卫**：`mk(tag, cls, text)` 走 `textContent` 路径，
  用户/服务端数据从结构上不可能变成 HTML。`TestAppJSInnerHTMLRatchet` 锁住 `innerHTML`
  赋值数不超过基线 79（只减不增）；`TestAppJSServerFieldsEscaped` 钉死拼 HTML 的行里
  服务端字段必须经 `esc()`（精确到字段，注入未转义的 `s.nickname` 时精确报行号并 FAIL）。
  迁移示范 `toastAction` 20 行→8 行，签名不变。不叫 `el()` 是因为 `app.js` 已有 10 处
  局部变量 `const el = ...` 会遮蔽。不做全量迁移：79 处 `innerHTML` 承载焦点快照 /
  a11y / SVG，已逐行核过 42 行含服务端字段的拼接全部经 `esc()`，现状在 XSS 上是干净的。
  验证：30 包全绿；DOM 桩上执行发货版 app.js 的 `mk()` 10 项断言全过（含 XSS 两条：
  不生成元素子节点 + 原始字符串完整成为文本）。

### 修复

- **一键更新功能的裸 `confirm(` 违反门禁**：`app.js` 的 `applyUpdate` 用了原生
  `confirm()`，`TestAppJSNoNativeConfirm` 红了（HEAD 没有，是待发版改动引入的）。
  迁到 `askConfirm(..., { title: '一键更新', okText: '更新并重启' })`，与站内其它
  确认弹窗同风格（role=dialog + 焦点陷阱 + Esc=取消）。

- **Anthropic `/v1/messages` 缓存命中恒为 0**：`anthropicUsageFromOpenAI` 与流式
  `endWith` 都硬编码 `cache_read_input_tokens: 0`，而上游 WorkBuddy 实际返回了
  命中数（`prompt_cache_hit_tokens` / `prompt_tokens_details.cached_tokens`），
  导致 Anthropic 协议客户端（ZCode 等）的「提示词缓存命中率」永远显示 0.00%，
  命中与未命中在计费上无法区分。现改为复用 `upstream.UsageCacheHitTokens`
  多别名取值并透传。
  口径按 Anthropic 官方定义落位：`input_tokens` 只算未命中部分，命中部分单列
  `cache_read_input_tokens`，两者相加 = 上游 `prompt_tokens`（避免客户端求和
  重复计数）；命中数大于总输入时钳到上限，不产生负数。
  `cache_creation_input_tokens` 保持 0（WorkBuddy 是 OpenAI 风格前缀缓存，无
  「写入缓存」计费维度）。
  落点：internal/server/anthropic_response.go；回归测试见
  internal/server/anthropic_test.go 的 `TestAnthropicUsageCacheHitPassthrough`
  （4 组别名/边界）、`TestAnthropicNonStreamCacheUsage`、
  `TestAnthropicStreamCacheUsage`。
  实测（同一 1082 token 前缀连发两次）：修复前两轮均 `cache_read=0`；修复后
  第二轮非流式 `cache_read=896 / input=186`、流式 `cache_read=768 / input=227`，
  与 `/v1/chat/completions` 报出的上游命中数一致。

## [1.24.0-panel] - 2026-11-26

### 新增

- **`stream_options.include_usage` 流式契约补齐**：客户端请求带该字段而上游
  全流未发 usage 帧（故障/截断/空 choices 流）时，网关在 `[DONE]` 前合成一帧
  `choices=[] + usage` chunk（usage 取 chatStatsReader 捕获的末帧观测；无观测
  则不编造）。修复 Codex / 部分 OpenAI SDK 在异常流上丢失 token 统计的问题。
  落点：upstream/sse.go 新增 `WithUsageInjection` option，server/handler_chat.go
  解析请求字段并接线。
- **Responses 流式错误形态转换**：`responsesStreamWriter.Write` 识别 Chat 形态
  `{"error":...}` 错误体（chatCompletions 轮转失败后的直写输出），降级为
  `response.failed` 事件 + `[DONE]`，不再被静默吞成「正常 completed 的空回复」。
- **api() 封装 `raw` 选项**：`api(path,{raw:true})` 返回原始 Response 给
  二进制/流式场景（导出、备份下载），401 弹密钥框与错误归一化与 JSON 路径一致。
- **模型白名单 `models.whitelist`**（热生效）：空 = 不启用（与现状一致）；非空后
  仅名单内模型可用——`GET /v1/models` 只列名单内（再减 Hidden 黑名单），chat
  点名调用名单外直接拒绝。条目口径与 Hidden 相同（裸名两域生效、`cn:`/`global:`
  前缀单域生效）；Hidden 在白名单之后叠加，别名映射不能绕过。
- **来源 IP 白名单 `server.allowed_ips`**（需重启）：CIDR 或精确 IP 条目数组，
  空 = 不启用。启用后仅命中来源可访问 `/v1/*` 与 `/panel/*`；`/healthz` 与
  `/status` 豁免（探活不被误拦）；回环地址（127.0.0.0/8、::1）始终放行，本机
  面板不会把自己锁门外。非法条目启动 fail fast。闸门位于限流器之前，被拒请求
  不进台账、不耗令牌桶。
- **扫码批量纳管**（对齐竞品 ithtelab/workbuddy-manager）：添加账号弹窗新增
  「批量纳管」折叠区，一次发起 1..10 个 OAuth 授权会话（`POST /panel/api/login/
  batch/start` 返回批次号与各链接），前端 3s 聚合轮询（`GET .../batch/poll`）
  逐行显示等待/成功/失败；完成的会话复用单号流程的落盘 → 审计基准重置 →
  热加载 → 签到 → 余额刷新收尾（`finalizeLogin` 提取共享，单号 loginPoll 同步
  切换到该路径，行为零回归）。会话数上限 `loginBatchMax=10` 防一次打满上游
  限流；批次会话过期回收与单号同 TTL。
- **密钥分组分发 `key_groups`**（热生效，对齐竞品「密钥分组分发」）：每组一个
  独立 API key（`{name, key, models, rpm}`），可绑定组内模型白名单（chat 点名
  与 `/v1/models` 列表两侧同时收窄，判据收敛在 `hiddenModelForGroup`）与组级
  RPM 限流（组名单桶共享，超限 429 带组名与 Retry-After）。主 `api_key` 始终
  有效（管理面/旧客户端）；分组经 `httpauth.VerifyAnyGroup` 常量时间比对命中
  后注入请求 ctx。`api_key` 为空但配置了分组时鉴权面只剩分组（避免空主 key
  恒 true 绕过）。归一化丢弃空 key 组、组名缺省补齐 `group-N`。

### 修复

- **导入接口上传放大攻击面**：`importCockpit` 入口加 `MaxBytesReader`（64MB
  整包硬上限）、单文件 32MB、单次文件数 64、zip 内 json 条目数 512、解压后
  累计 32MB 五道防线——此前 `io.ReadAll` 无上限，zip 炸弹可撑爆内存。
- **任务队列轮询偶发卡死**：后端 `q.started=false` 时前端只 `return` 不清
  `setInterval`，任务中心停在旧状态直到切视图。改为清定时器并渲染空态。
- **登录/重登轮询无可见性门控**：后台标签页持续打 `login/poll` 至会话过期，
  两处补 `document.hidden` 判断（与主轮询同口径）。
- **loadOverview 响应竞态**：5s 轮询与动作后刷新并发时，慢的旧响应覆盖新状态。
  加请求序号 `overviewReqSeq`，只落地最新响应。
- **usage.Recorder.Start 无幂等保护**：重复调用会起多个 ticker goroutine 并发
  flush；加 `sync.Once` 保护（停机 final flush 链路 main.go SIGINT/SIGTERM →
  defer Stop 已完整，无需新增 signal 钩子）。
- **pool 等权重洗牌同种子隐患**：每次 pick 新建 time-seeded `rand.NewPCG`，
  Windows 时钟粒度约 0.5ms 下连续 pick 可能同种子洗牌雷同。改用
  `math/rand/v2` 并发安全全局源。
- **日志视图 5s 全量重建**：`loadLogs` 每次轮询整段 `innerHTML` 重绘，清空
  用户选区、打断阅读。加内容指纹（首/末条 + 条数）比对，一致时跳过重绘。
- **Responses / count_tokens 不进请求台账**：`/v1/responses` 与
  `/v1/messages/count_tokens` 此前无 RequestLog 记录、无 X-Request-Id 响应头，
  与宣称的 OpenAI 兼容口径不一致。ServeHTTP 台账分支补齐两路径。
- **导入/导出/备份下载绕过 api() 封装**：4 处裸 fetch 自行处理 401（行为与
  封装不一致，密钥过期时静默失败）。统一走 api()（raw 模式），删除重复的
  手写 Authorization 头拼装。

## [1.23.1-panel] - 2026-11-23

### 修复

- **会员档位读取每轮全量 404（面板胶囊不显示、日志刷屏）**：上游 CN 侧
  `/v2/billing/meter/get-user-resource-summary` 已在网关层下线——POST/GET 均返回
  `{"error_msg":"404 Route Not Found"}`，而无 `/v2` 的同名路径可达业务层（真实 token
  实测 200，`data.IsPaidUser` / `data.SubscriptionPackageName` 字段与解析侧同形）。
  此前 `summaryMeterPaths` 对 CN 只给 `/v2` 单路径、没有 fallback，于是每次余额刷新
  都撞 404；又因失败不写 `tierFetchedAt`，`TierNeedsFetch` 恒为真，全池每
  `balance_refresh_minutes`（默认 10 分钟）重试一轮。现两个 realm 统一「无 `/v2` 优先、
  带 `/v2` 兜底」，仍由 `billingMeterJSON` 的 404-only fallback 生效（401/403 直接
  返回，不掩盖鉴权失败，也不会把读失败写成 free）。解析侧零改动。新增 4 例测试
  `summary_paths_test.go`。**同族端点未动**：余额 `/v2/billing/meter/get-user-resource`、
  签到 `/v2/billing/meter/daily-checkin`、上报 `/v2/report` 的 `/v2` 路径实测仍在。
- **密钥弹窗按 Enter 触发整页重载**：`#keyVeil` 的单字段表单用
  `<form onsubmit="return false">` 防隐式提交，但该内联事件处理器被页面自身
  CSP（`script-src 'self'`，无 unsafe-inline）**静默拦截**（仅一条 console
  warning，界面零报错）——按 Enter 时单字段表单的隐式提交照常发生，整页
  重载、密钥白输。form 只承担「防提交」职责，无任何表单语义依赖（CSS 与 JS
  均未以标签选择器引用），改为 `<div style="display:contents">`。
- **回收站 / 备份列表分隔线渲染成近黑色实线**：app.js 两处模板（回收站行
  `loadTrash`、备份行 `loadBackups`）的 `border-bottom:1px solid
  var(--line-1)` 引用了不存在的变量 `--line-1`（令牌表只有 `--line` /
  `--line-soft`），整条属性静默失效回退 `currentColor`。改为语义一致的
  `var(--line-soft)`。
- **后台标签页轮询不暂停**：`setInterval(refreshVisible, 5000)` 无可见性判断，
  而浏览器隐藏态只把定时器节流到 ≥1s（5s 周期基本不受影响），面板挂在后台
  标签页就持续打 `/panel/api/overview`。`refreshVisible` 开头加
  `if (document.hidden) return;`。
- **离线指示在运行日志 / 任务中心视图失真**：`markPoll(true/false)` 只接在
  `loadOverview` 的成功 / 失败路径上，停在这两个视图时后端挂掉，左下角
  「连接断开」指示不更新。`loadLogs`（成功 + 失败 catch）、`reattachQueueView`
  与任务队列轮询 interval（`startQueuePolling` 的 3s tick，停表前是任务中心
  真正的持续出口）三处入口补齐 `markPoll` 回报，与 `loadOverview` 行为对齐。

### 新增

- **前端门禁 `TestIndexHTMLNoInlineEventHandlers`**：断言 index.html 不得出现
  `\son[a-z]+\s*=` 形式的内联事件处理器（正则以属性边界空白起始，避免误报
  `content=` / `data-tone=` / `aria-controls=` 这类词中含 on 的合法属性）——
  严格 CSP 下内联事件处理器全部静默失效，与既有 `TestIndexHTMLNoInlineScript`
  同族。
- **前端门禁 `TestCSSVarReferencesResolve`**：提取 index.html + app.js 全部
  `var(--x)` 引用，断言每个变量都有定义出处（index.html CSS 令牌表、app.js
  内联 style 动态赋值、`setProperty('--x')` 三者之一），防「未定义变量 →
  整条属性静默失效」再犯（`--line-1` 即先例）。
- **前端门禁 `TestAppJSNoNativeConfirm`**：断言 app.js 不得出现标识符边界处的
  裸 `confirm(` 调用（正则要求 `confirm(` 前无标识符字符，`askConfirm` /
  `settleConfirm` 不误报）——原生 `confirm` 一旦回流立即红。做红绿双向验证：
  迁移后文件 0 命中，含 `!confirm(` 的样本命中且不波及站内确认。

### 变更

- README：面板章节「左侧导航分四个视图」纠偏为实际的七个视图，功能表补上
  漏列的「积分构成」与「任务中心」。
- **4 处原生 `confirm()` 迁站内 `askConfirm`**：彻底删除账号（回收站行）、清空
  回收站、一键完成可自动任务、执行全部待办仍在用原生 `confirm`（同步阻塞、
  样式不可控、读屏读不出按钮语义，与账号「移除 / 禁用」已迁站内的做法不一致）。
  统一迁 `askConfirm`（role=dialog + 焦点陷阱 + Esc=取消），危险操作传语义化
  `okText`：彻底删除 / 清空回收站 / 开始执行 / 启动队列。

### 安全

- **弱密钥启动校验：堵住写守卫的样例值旁路**（后端设计专项分析发现的 P1）。`config.example.json` 给出的 `"api_key": "test_key"` 照抄后，`insecure_write_guard` 仅判 api_key 非空即完全旁路——非回环监听下等于「有鉴权之名、无鉴权之实」的全功能暴露。新增启动校验 `checkAPIKeyStrength`：弱密钥（等于样例值 / 长度 <12）在**回环监听**下仅 WARN（本地自用不破坏现状），在**非回环监听**下拒绝启动并给出修复路径，`WB2A_ALLOW_WEAK_KEY=1` 显式豁免（内网信任环境自担风险）。顺带提取 `listenIsLoopback` 供写守卫与校验共用。新增 14 项子用例测试（判定 7 + 分级 7，含豁免与空 key 交写守卫兜底场景），`go test ./cmd/server/` 全绿。

### 变更

- **内部错误响应收敛 + 机器可读 code（后端设计专项分析 P1/P2）**：新增 `writeErrCode`——IO / 内部状态类失败的细节只进服务端日志（`logx.Errorf`），客户端拿稳定文案 + `code` 字段（`config_load_failed` / `body_read_failed` / `backup_failed` / `trash_list_failed` / `reqlog_query_failed` 共 5 处接入）；此前 `err.Error()` 原文回传可能泄露路径等内部信息。校验类错误（需把具体原因回显给用户，如 `SaveConfig` 字段校验）保持 `writeErr` 原文回显不变。
- **用量落盘窗口收紧**：`flushInterval` 30s → 10s——kill -9 / 断电时最多丢这个窗口内的用量（SIGTERM 路径已由 Stop 的 final flush 覆盖、落盘本身是 safefile 原子写 + .bak 回退、无变更时 dirty 检查直接跳过写盘），代价是有变更时写盘频率 ×3，用量文件体量小可接受。
- **OAuth 登录会话回收补齐**：过期 state 回收提取为 `pruneExpiredLoginsLocked` 并在 `loginPoll` 分支同样调用——面板常驻下前端轮询不会停止，此前只在 `loginStart` 回收时反复 poll 的过期 state 会一直占位。
- **README 密钥管理建议**：生产 / 非回环部署建议用 `WB2A_API_KEY` 环境变量覆盖（`config.json` 的 `api_key` 为明文落盘、env 优先级更高且不入盘），并同步说明启动时的弱密钥校验行为。

## [1.23.0-panel] - 2026-11-19

### 新增

- **到期分布视图控件（PR-3）**：「积分到期分布」header 新增**排序选择器**
  （按剩余天数 ⇄ 按金额，金额降序同额按天数兜底；偏好写 `localStorage
  pkExpirySort`，与 pkSort 同模式）与**「仅看 ≤7 天」开关**（会话级，对应
  「今天要不要处理」）。过滤后为空时给专属空态「≤7 天内无到期积分」。重渲染
  （排序/开关/刷新）前后保持图表 `scrollTop`；图例 solo/多选过滤态跨重渲染
  保持（`pkFilterUids` 为模块级 state，渲染尾部 `applyPkFilter` 恢复）。
  **刻意不做**：百分比模式（track 的 flex 布局本身即按占比分配，两种模式视觉
  差异趋近于零）；按包类型堆叠（会与图例的按账号过滤语义冲突）。
- **前端守卫 `TestIndexHTMLPackagesControls`**：钉住 `#pkExpSort` / `#pkExpWeek`
  必须存在于 `#view-packages`、app.js 必须包含 `pkExpSort`/`pkExpWeek`/
  `LS_PK_EXP_SORT`/`viewRows` 接线。
- **积分到期分布自定义 tooltip（PR-2A）**：替代原生 `title`（弹出 ~1.5s 且样式
  不可控）。`#pkTooltip` 单例（`role=tooltip`，`pointer-events:none` 不遮挡鼠标），
  事件委托绑在 `#pkExpiry` 上（621 个 segment 逐个挂监听不可取）。显示 80ms 内出现，
  内容 = 账号（粗体头）+ 包名 + 积分 + **占本行百分比**（`data-pct` 渲染时算好）+
  到期时刻与相对时间；定位 segment 上方居中，越上界翻下方、左右夹紧视口 8px。
  segment 数据源复用 aria-label（`pkParseSegLabel` 纯函数解析，解析失败降级为
  只显示可得字段），不新增膨胀 dataset。
- **图例点击过滤（PR-2B）**：图例项升级为 `role=button` + `tabindex=0` +
  `aria-pressed`。单击 **solo**（只看该账号，再点恢复）、**Shift+点击/Shift+Enter**
  多选增删、**Esc** 一键恢复全部。过滤只切换 segment `display` 与图例
  `on/off` class——不重渲染、不丢滚动位置；选中态语义切换由 `pkToggleFilter`
  纯函数承载（logic.js，含不修改入参的 Set 约束）。原生 `title` 从 segment
  模板移除（信息并入 aria-label），避免系统 tooltip 与自定义 tooltip 双弹层。
- **前端守卫 `TestIndexHTMLPackagesTooltip`**：钉住 `#pkTooltip` 必须存在且初始
  hidden、app.js 必须包含 tooltip/filter 接线函数、segment 模板不得重新出现
  原生 `title`、图例模板必须保留 `role=button + tabindex + data-uid` 锚点。
- **积分构成视图顶部新增 KPI 摘要区**（`#pkKpi`，5 张卡）：7 天内到期 / 14 天内到期 /
  30 天内到期 / 未用总量 / 7 天高危账号 TOP3。7 天占比 >10% 染红、>3% 染黄、其余绿；
  高危账号列出按「7 天内将到期积分」排序的前 3 个昵称。复用既有 `.kpis` / `.kpi` /
  `c-bad|c-warn|c-ok|c-accent` 调色板，浅色 / 深色主题均已通过 WCAG AA 对比度。
- **「更新于 HH:MM:SS」数据新鲜度时间戳**：积分到期分布卡片右上角新增
  `#pkExpiryUpdated`，每次 `renderExpiryDistribution` 重渲染时同步刷新；加载中与
  失败分支会同步清空，避免陈旧时间误导（`aria-live="polite"` 供屏幕阅读器自动播报）。
- **前端 DOM 守卫 `TestIndexHTMLPackagesKPI`**：钉死 `#pkKpi`（必须用 `.kpis.k5`
  五列变体）与 `#pkExpiryUpdated` 必须存在于 `#view-packages` 之内、且 KPI 容器
  在 `#pkExpiry` 之前；改丢 id 或调整顺序都会立刻红。

### 变更

- **积分到期分布 Y 轴标签双行化**：单行「N 天」改为「MM/DD（粗体等宽）」+「剩 N 天
  （灰色弱化）」两行，消除「1 天」与「11/19」之间的心算；剩余 ≤3 天的行追加
  `.pk-day-urgent`，日历日与「剩 N 天」同步染红，无需读合计即可定位急迫行。
- **右侧「剩余积分」合计列分级染色**：复用 `logic.js` 新增的 `pkCreditLevel`
  纯函数——合计 ≥1500 染 `--bad` 加粗（`.pk-credit-bad`），≥800 染 `--warn`
  （`.pk-credit-warn`），<800 保持原色。阈值取自实测分布（多数行 500~3000），
  只突出真正的大头。
- **行高与条形尺寸微调**：`.pk-expiry-track` 高度 9px → 13px（hover 命中区扩大
  44%），行 min-height 30px → 26px（Y 轴双行更紧凑）；网格列宽 64/1fr/72 调整为
  78/1fr/84，匹配双行 Y 轴与等宽合计数字。
- **KPI 调色板新增 `.kpis.k5` 五列变体**（原仅 6/4 两档）：≤1180px 退化为 3 列、
  ≤700px 退化为 2 列，与既有 `.kpis` 行为一致。

### 测试

- `internal/panel/logic.js` 新增 `pkCreditLevel(credits)` 纯函数；
  `internal/panel/logic_test.js` 追加 10 条边界断言（0/799/800/1499/1500/大值
  /null/undefined/非数字/负数），覆盖率仍 100%（115 例全绿）。
- `internal/panel/frontend_test.go` 新增 `TestIndexHTMLPackagesKPI`：祖先链断言
  `#pkKpi` 与 `#pkExpiryUpdated` 必须挂在 `#view-packages` 内、KPI 必须先于图表；
  反向验证（删除 id 后立刻失败）。
- **真实点击走查**（chrome-devtools MCP，dark + light 双主题截图比对）：
  打开 `#packages` → KPI 5 卡渲染（实测 2 bad / 1 warn / 2 accent，匹配阈值规则）
  → 36 行双行 Y 轴 + 3 行 `.pk-day-urgent` + 14 行 `.pk-credit-bad` + 15 行
  `.pk-credit-warn` → 点「刷新」按钮 → 时间戳更新（22:28:49 → 22:31:33）、KPI 数值
  实时刷新（10.3k→10.4k、51.9k→52.3k）、高危账号列表随数据变化重排。`dupIds` 为空，
  `pkKpi.closest('#view-packages')` 与 `pkExpiryUpdated.closest('#view-packages')`
  均为 true。

## [1.22.1-panel] - 2026-11-19

### 修复

- **`TestRunAllDisabledNoSpinNoCalls` 长期失败导致 CI build/publish 被跳过**：1.22.0
  引入夜猫子任务（blackcat）时没同步更新该用例——测试仍按「四类任务全禁用」构造配置，
  blackcat 没被禁用，启动补跑真的打了一次上游（`upstream calls=1 want 0`）。`test` 与
  `race` 两个 job 因此常红，`build` / `publish` 一直 skipped。补上
  `BlackcatDisabled: true`，并在注释里钉住「新增任务族必须在此处一并加开关」。
- **账号池操作列按钮被裁切**：`#accTable` 是 `table-layout: fixed`，操作列定宽
  `88px`，扣掉左右 padding 20 只剩 68，而最宽的状态按钮组是「查看详情」68 +
  间距 5 + 「⋯」26 = 99（需 119），右侧「⋯」被 `overflow:hidden` 裁掉一半，界面
  看着像少了按钮。列宽改为 120px（`internal/panel/index.html`）。
- **模型与档位表头压住首行**：`sticky` 的 `top` 相对**最近滚动容器的 scrollport**，
  而 `.tbl-wrap` 的 `overflow-x:auto` 已使它成为滚动容器。`top: var(--topbar-h)`
  因此把表头永久钉在容器顶下方 67px 处，首行（`cn:glm-5.3` 等）反而显示在列标题
  **上方**并留一条 62px 空白。新增 `.tbl-wrap thead th { top: 0 }` 覆盖规则。
- **模型表容器化**：该表 54 行约 4400px 高，此前只跟页面滚，吸附表头在滚动过渡期
  没有容器裁剪兜着（HANDOFF §4.0 记录的「行悬到表头上方」形态）。改用既有的
  `.tbl-wrap scroll-y` 容器（HANDOFF 已写明该方案）。
- **`--topbar-h` 与实际不符**：变量写 62px，实测顶栏 66.7px（`button.xs` 在 14px
  正文下有 37.7 高，旧注释按 33 算），账号表滚动容器高度因此多算一条行的零头。
  改为 67px。

### 新增

- **三条前端布局回归测试**（`internal/panel/frontend_test.go`）：
  `TestIndexHTMLAccountActsColumnFits`（操作列宽必须 ≥ 内容 99 + padding 20，且不得
  无脑给宽）、`TestIndexHTMLStickyHeaderInsideScroller`（`.tbl-wrap` 内表头吸附必须
  为 0 且覆盖规则在基础规则之后）、`TestIndexHTMLModelTableScrollContained`（模型表
  必须挂在 `scroll-y` 容器内）。三条均已用原始代码反向验证——未修复时全部失败。
- **Windows 一键升级脚本 `scripts/upgrade-windows.cmd`**：把「下载资产 → sha256 校验 →
  停任务 → 备份 → 换装 → 拉起 → 健康检查」固化为单脚本（用法：在部署目录管理员运行
  `upgrade-windows.cmd v1.22.0 wb2api`，第 3 参 `1` 为 dry-run）。安全设计三件（每件都有
  真实事故背书，见 HANDOFF §5 2026-11-16 事故条）：①任务存在性硬闸——任务名不存在直接
  FATAL，绝不「停一个不存在的任务、杀一个真实进程」；②参数经自提权**显式传递**——
  RunAs 重建的进程不继承 shell 环境变量，DRYRUN 曾因此丢失导致误杀生产；③健康检查失败
  **自动回滚**（恢复备份 exe 并重启任务，不再只打印提示）。sha256 与 CI checksums 不符
  即中止；下载带断点续传（沙箱截断大资产的既有坑）。已在 A 机完成 dry-run 正负双路径
  验证（文件零变更 / 假任务名被硬闸拒绝）。

## [1.22.0-panel] - 2026-11-16

### 新增

- **截断自动续写（continue）——R2-2 主体**：上游 `finish_reason=length` 且本段为纯
  文本/推理输出时，同账号同模型补发「已输出内容作 assistant 前缀 + 续写指令」的请求，
  多段帧拼成**一条客户端可见的连续 SSE**（终端帧吞掉、usage 跨段合并、`[DONE]` 仍只
  出现一次）。对 Codex / Claude Code 这类连续执行客户端是兼容性补齐：此前 32000 输出
  token 处被截后客户端重发几乎不带前段输出，等于重新生成。单请求最多 8 段；累计输出
  上限 = 本轮档位下限 × 4（无档位时兜底 32768）。新增 `internal/server/continue.go`。
  - **不续写的形态**（宁可少续不可续错）：客户端显式带小额度（`max_tokens` < 32000 且
    未经网关抬升）、本段含工具调用分片（残缺 JSON 拼接更糟）、有 error 帧 / 流内失败帧、
    客户端已断开、累计输出到顶。
  - **断流盲重试**：段在无 `finish_reason`、无 `[DONE]` 的情况下结束（上游偶发断流）
    且已产出内容时，允许一次盲重试（每请求一次），并把「截断」如实落到客户端可见的
    协议字段（`finish_reason: length`）——此前只记日志，客户端看到的是「被标 completed
    的中途截断」。
- **预告式收尾救援（narration）**：`finish_reason=stop`、正文非空但尾部停在预告符
  （冒号 / 省略号 / 未闭合代码块 / 无句末标点）且请求是工具会话（声明了 tools **且**
  历史里有工具轮）时，补发「你停在一句预告上」指令续写一次。正文含工具调用标记
  （DSML / XML 形态）时一律不救——那本身就是一次调用，续写会造出第二次执行。
  新增 `internal/server/narration.go`。
- **安全续写（toolonly）**：`stop` + 短正文（< 2000B）+ 末条消息是工具结果 +
  `prompt_tokens ≥ 20000` 时试续一次，**只采纳工具调用、正文整段丢弃**。用于「模型
  刚看完工具输出却只写一句就收尾」这一类；因为句号收尾里也有大量正常短答，所以只认
  工具调用这一个采用条件。新增 `internal/server/toolonly.go`。
- **流式空截断救援（streaming starved）**：本段 `length` 或「思考完直接 stop」且正文
  0B 时，同额度关思考重发一次（每请求一次），在段边界就地换段、客户端无感。补齐
  1.20.0 只做非流式版的缺口。见 `internal/server/starved.go` 的 `tryStarvedRetry`。
- **输出预算下限（`upstream/output_budget.go`）**：`MinOutputBudget(effort)` /
  `EnsureMinBudget` / `ApplyMinOutputBudget`——思考与正文共用同一份 `max_tokens` 时，
  客户端给的小额度会先被思考吃掉一半，正文断在句子中间。抬的是**上限**不是目标长度
  （模型写完自然停，不额外计费）。续写/救援段从原始 body 重建、拿不到首段抬升，故
  用 `EnsureMinBudget` 显式补回。
- **签到启动补跑 + 补跑去重（runstamps）**：进程停机跨过当天时点后重启时，把「今天
  时点已全过且还没补过」的任务族补跑一轮（此前只有「迟到唤醒」补跑，管不到进程本身
  没在运行）。补跑标记落盘到 `runstamps.json`（与 `state_file` 同目录），只记日期不记
  时刻、只保留当天条目，反复重启不会重复打上游。新增 `internal/scheduler/runstamps.go`
  + `missedToday` / `catchUpMissed`。
- **`doctor` 自检命令（`cmd/doctor`）**：一次性输出「人类可读摘要 + 单行 JSON」，检查
  配置加载 / 监听与鉴权组合安全性 / 账号池与 token 有效期 / 数据目录可写性 /
  `state.json` 与 `runstamps.json` 可解析性 / 六族排程与下次触发时刻 / 可选的上游
  连通性探测（`-offline` 跳过）。**只读**，不改状态、不刷 token，可对生产部署直接跑。
  退出码 0 全绿 / 1 有 error / 2 配置加载失败。
- **README 英文版（`README.en.md`）**：与中文版 19 个 h2 章节逐一对应的完整英文镜像
  （1025 行对等），代码块、命令、字段名、端点、错误码原样保留；顶部 `简体中文 | English`
  双向语言切换。
- **`CONTRIBUTING.md`**：开发环境 / 构建与测试门禁 / 代码规范（gofmt、safefile、cst、
  logx、前端 id 唯一性与 DOM 祖先链断言）/ Conventional Commits 中文提交规范 / 文档
  同步要求 / 参照上游协作规则 / PR 流程。
- **README 目录（TOC）**：17 个二级章节的手写锚点清单，置于徽章与截图之后。
- **README 快速开始三步 TL;DR**：GHCR 拉取 → 健康检查 → 面板加号，置于「快速开始」
  顶部；下方原四种部署方式详解保持不变。
- **README 徽章**：补 License 与 Release 两个动态徽章。

### 变更

- 版本号 `1.21.0-panel` → `1.22.0-panel`（`cmd/server/main.go`）。
- **流式路径接线**：`handler_chat.go` 的流式分支改为
  `上游 body → continueReader → chatStatsReader → StreamHint`（此前是
  `body → chatStatsReader → StreamHint`）。`continueReader` 成为三条适配器
  （chat / Responses / Messages）共用的唯一接缝，故截断终态、usage 合计与多段拼接
  三处语义天然一致。资源关闭由 `continueReader.Close()` 统一承担（切段时关旧段）。
- **`.gitignore`**：放行 `README.en.md` 与 `CONTRIBUTING.md` 入库。
- `README.md` 的「余额后台刷新」由错位的二级标题降级为 `####` 子节（原位置在
  `## API 端点` 下但内容是余额刷新，与真正的端点表重复同名）。

### 修复

- **README 章节标题错位**：原 `README.md` 第 652 行附近有一处 `## API 端点`，其内容实为
  「余额后台刷新」（真正的端点表在同文件后面的 `## 🔌 API 端点`）。标题重名会让 TOC
  与读者都定位到错误章节，已降级为该节说明。

### 测试

- 新增 `internal/server/continue_test.go`（9 例）：续写拼接与 `[DONE]` 唯一性、显式小额度
  不续、工具分片不续、续写失败降级、断流盲重试、累计到顶停止、空截断关思考重发、
  完整流零改动、**handler 级端到端续写**（验证接线生效）。
- 新增 `internal/server/narration_test.go`（7 例）：尾部形态判定（6 种未完 / 5 种已完）、
  工具标记豁免、预告句救援与指令文案、无工具轮不救、toolonly 采纳工具调用、
  toolonly 丢弃纯正文、短 prompt 不救。
- 新增 `internal/upstream/output_budget_test.go`（6 例）：档位表、抬升、四种「不猜」
  情形、`EnsureMinBudget`、三别名读取、`ThinkingSwitchSupported`。
- 新增 `internal/scheduler/runstamps_test.go`（7 例）：时点全过才补、已补不重复、
  禁用不补、损坏当空表、只留当天、无路径零行为、`catchUpMissed` 落盘。
- 新增 `cmd/doctor/main_test.go`（7 例）：全绿 / 过期 token 判 error / 配置损坏 /
  配置缺失 / 非回环空 key / runstamps 损坏判 warning / 排程摘要。
- 全量 `go test ./... -count=1` **28 包全绿**；`gofmt -l ./cmd ./internal` 零输出。

- **README 补面板实拍截图**：`docs/screenshots/panel-accounts.png`（1280×860，全新实例空态，
  不含任何真实账号数据）——账号池页展示统计卡、状态 / 标签 / 风险筛选与签到 / 保活 / 旅行 /
  活跃上报等一键运维入口。截图取自本地 `build/wb2api-dev.exe` 无鉴权空实例（Chrome headless
  渲染），README 徽章区下方居中展示。（`README.md`）
- **社区健康文件四件套**：新增 `SECURITY.md`（私密漏洞上报通道 + 「自部署服务边界 /
  auths/ 明文凭证保管 / 面板鉴权」安全边界说明）、`.github/ISSUE_TEMPLATE/`（bug /
  feature 模板与 config.yml）与 `PULL_REQUEST_TEMPLATE.md`；`.gitignore` 的 `*.md`
  规则放行 `SECURITY.md` 入库。（`.gitignore`）
- **开发期构建规范脚本 `scripts/build-dev.sh`（杀软误报规避流程化收口）**：2026-11-12 晚
  agent 临时验证构建（`go build -ldflags "-s -w" -o %TEMP%/wb2api_verify.exe ./cmd/server`）
  被火绒实时防护判 `HEUR:VirTool/Obfuscator.a` 删除——部署目录虽已加白（见 1.21.0 事件
  条目），但 %TEMP% 里的临时构建不受信任区保护。脚本固化三条规避规范：①输出到仓库
  `build/` 目录（不进 %TEMP%，"临时目录新 exe"是杀软高危画像）；②不带 `-s -w`
  （保留符号表——剥符号是恶意软件典型对抗手法、误报画像里权重最高的信号）；③构建前
  无条件重新生成 PE 版本资源（syso 是生成物，曾发现构建 FileVersion `1.20.0-panel`
  滞后于源码 `appVersion 1.21.0-panel`），并默认走 goproxy.cn（直连 proxy.golang.org
  每次 `go run pkg@version` 查询会 TCP 超时等待 20~30s）。构建后输出大小与 SHA256
  供误报提交直接取用。实测产物 `build/wb2api-dev.exe`（16 794 112 字节，SHA256
  `C11A2F5A…8456`，FileVersion `1.21.0-panel`）落盘存活未被火绒拦截，`-h` 冒烟通过。

## [1.21.0-panel] - 2026-11-12

### 新增

- **Windows PE 版本资源注入（治杀软启发式误报）**：火绒实时监控把 A 机部署的
  `1.19.3`/`1.20.0` 两个自编译 build 判为 `HEUR:VirTool/Obfuscator.a` 秒杀
  （此前腾讯电脑管家对源码目录 `go build` 产物 3 秒即清，见 HANDOFF §4.0.4）。
  根因是自编译 Go 产物「无签名、无版本资源、无产品信息」的裸二进制画像命中
  启发式规则。治本：新增 `scripts/gen-versioninfo.sh`——版本号从 `appVersion`
  单一事实来源派生，经 `go-winres@v0.3.3` 生成 `rsrc_windows_amd64.syso`
  （平台限定命名，仅 windows/amd64 构建自动链接，linux/darwin 交叉编译不受
  影响），`go-binaries.yml` windows 矩阵项构建前自动注入；产物 exe 自此带
  ProductName / FileVersion / CompanyName 等完整 VERSIONINFO。工具选型注：
  goversioninfo@v1.2.0 产物在 go1.27 内部链接器报「unknown relocation
  type 7」，不可用。

### 修复

- **用量页多处重叠修复（均值标签被首柱遮挡 + 明细表行穿表头）**：
  - **均值线标签落点避让**（`internal/panel/app.js` 新增纯函数 `usAvgLabelPlacement`）：
    旧实现固定画左侧 `x=PL+5`，而首柱恰好从 `PL` 起画——首柱高过均值线时柱子
    后绘制直接盖住文字前缀（2026-11-11 实案："均值 55.22M" 被 22:30 的 66M
    首柱盖成 "值 55.22M"）。候选「线上左→线上右→线下左→线下右」按与柱体/
    峰值标注的矩形相交检测取第一个不冲突落点；node vm 单测
    `TestAppJSUsageAvgLabelPlacement` 覆盖四场景（首柱盖左上/峰值占右上/
    全冲突兜底/无冲突默认）。
  - **用量明细/积分扣除表容器化**（`internal/panel/index.html` 新增 `.scroll-y`）：
    两表从「跟页滚 + 吸顶栏」改为「限高容器内滚 + 表头吸容器顶」——跟页滚的
    sticky 表头在吸附过渡期会把第一行数据裸露到吸住的表头上方（跟页滚的表
    没有容器裁剪兜着；2026-11-11 实案：69677d77 行悬在表头上方与卡片头之间）。
    行滚出容器顶即被裁剪，穿帮物理消失。模型表/任务表/逐包明细行数少、瞬态
    窗口小，保持原样（同类形态遗留，HANDOFF §5 记录）。
  - **X 轴刻度叠字**为上一轮 `usXAxisLabels` 修复的未部署部分，本轮随构建
    部署一并生效（2026-11-11 实案截图的 "223000" 粘连即旧版形态）。
  - 验证：27 包全绿 + 新单测 PASS；部署后 chrome-devtools 真实走查——均值
    标签落点=线上右且与柱体/刻度零相交、X 轴 8 刻度零叠字、两表重叠 0px +
    吸顶保持 + 表头遮挡栈正确。
- **空 text 段出站补位 + 11151 分类 + reasoning 镜像**（对齐参照上游 `f987bac`，
  源头为 hub 2026-11-08 实测，两条都是「同 body 换任何账号都必然失败」的形态）：
  - **空 text 段补位**（`internal/upstream/empty_text_part.go`）：上游对 `text` 为
    空串/缺失/`null` 的段整条拒绝（400 / code 11151）。这条**不可自愈**——客户端每次
    重试都重放同一段历史，多号池只会把坏请求在上游撞满一轮。出站前把空 text 段就地
    补一个空格（**只补值、不删段**：删段会改段落数量与下标，补空格对模型上下文无语义
    影响）。同时兜住一条隐蔽形态：**字符串 content 去空白后以 `[` 开头会被上游当
    parts 数组嗅探**，工具结果里的表单/按钮数组（`[{"type":"text","text":""},…]`）
    恰好命中——按同一口径嗅探、补值、重新序列化。纯空格放行（上游只判零长度不
    trim）、未知 type（`textarea` 等）不动、非数组对象不嗅探。
  - **11151 → `ErrEmptyContent` 分类**：出站补位漏网时的兜底。与 11133 同为请求级
    错误（同一 body 换任何账号都必然失败），**fail-fast 400 透传原文，不罚号不轮转**
    ——继续轮转的后果是把必然失败的请求伪装成「账号不可用稍后再试」（503），
    客户端会对它无限重试。`errmap` 守卫表同步表态。
  - **reasoning 镜像**（`internal/upstream/reasoning_mirror.go`）：Kimi / GLM /
    MiniMax / MiMo / Step / Space-Bunny 六家族按 `reasoning` 字段读历史思考段，
    客户端只发 `reasoning_content` 时上游看到的是「assistant 没思考」，多轮一致性
    校验挂。把**已有的非空** `reasoning_content` 镜像进空的 `reasoning`；
    **绝不新建字段、绝不填占位**（这六个家族没有「必须有该字段」的实测依据）、
    已有非空 `reasoning` 不覆盖、非 assistant 消息不动。与 thinking.go 的 deepseek
    补齐逻辑刻意分开：那份是补齐（空历史也填占位），这份是镜像。
  - 测试 5 例：数组形态矩阵（命中 3 + 反例 4）/ 嗅探字符串命中 / 嗅探 6 反例 /
    镜像纪律（命中 + 4 条反例 + 六家族前缀）/ 11151 分类。

- **传输层失败错误归因到账号**（`internal/pool/egress.go`，对齐参照上游 `bfdba51`，
  源头为 hub issue #271 实测事故）：拨号 / DNS / TLS 失败发生在上游看到账号之前，
  **不携带「这个号坏了」的任何证据**；原处置把它记进账号连败（`NoteFailures`），
  一次链路抖动会顺着轮转把最多 3 个恰好被选中的号记上连败，几轮请求就能把健康号
  拖进降权——hub 实测 4 小时 196 次 URLError 陆续降权 13 个号，而链路只断了几秒。
  本仓无 per-account 代理，**全池共享同一直连出口**，比上游场景更极端。
  - 改记**出口**（键 = `direct:<域>`，cn / global 分开——两域是不同上游域名与
    网络环境，共用一条阶梯会让一个域的抖动压住另一个域刚恢复的窗口）。
  - 出口退避秒级阶梯：1s 起、翻倍、封顶 15s、±25% 抖动（账号级阶梯是分钟级，
    几秒的链路抖动不该换来半小时不可用）。
  - 连续失败达 4 次请求**快速失败**（503），不再换号重试：同一出口换号只是把
    同样的等待与失败重复 MaxRotate 遍。
  - 刻意不改：`ErrClient`（未知 4xx）仍喂账号连败——那里有「这个号被拒」的证据；
    不做「成功即清零」（一次成功无法证明链路恢复）；状态不落盘（链路状态天然易失）。
  - 测试 9 例：连续计数与窗口重置 / 过期报 0 / 两域独立 / 空键忽略 / 上限防御 /
    退避阶梯断言 / 键按域分 / 零账号连败（核心断言）/ 达阈后只打 1 次上游。
- **SSE 单行粘帧拆分**（`internal/upstream/sse_frame_split.go`，对齐参照上游
  `afb5f22`，issue #197）：上游偶发把两个 chunk 塞进同一个 `data:` 行
  （`data: {a} {b}`），客户端按 SSE 规范把整行当一个 JSON 解析必然失败在
  「第二个对象」上（`Unexpected non-whitespace character after JSON at position N`），
  整轮对话作废且报错在读侧看不出是上游粘帧。
  - 拆分器按字节扫描（跟踪字符串转义与 `{}[]` 嵌套深度）把首尾相接的多个 JSON 值
    切成独立帧，逐个走常规规范化路径；**每个值单独验证 json 合法性——宁可少切
    （保持原样透传），也不产出半截对象把客户端带偏**。
  - 单帧最多拆 64 份（防极端畸形输入被切成上千次写）；数字 / 垃圾等无括号边界的
    形态切不开就保持原样（真实 SSE 帧都是对象）。
  - `data:` 帧以 `{` 开头却解析失败的，补 WARN（原样透传时线上完全查不到线索）。
  - 测试 7 例含端到端（粘帧进 → 两个独立合法帧出）。
- **用量图 x 轴时间标签重叠与同名混淆**（`internal/panel/app.js` 新增纯函数
  `usXAxisLabels`）：近 3 天窗口 7 个稀疏点的实案里，轴上相邻两个刻度
  "22:00 22:00" 挤在一起叠字。两处根因：①刻度按均匀目标吸附最近柱子后**直接
  输出**，数据断档两侧相邻柱子的标签在 x 方向贴穿；②小时桶标签只含 "HH:00"，
  跨天窗口里两天的同名小时文本完全相同，分不清是哪天。
  - 吸附结果输出前做两件事：**防重叠**——首末点必放，中间候选按间距贪心
    （中心距 < 两侧半宽和 + 呼吸空隙则跳过），末点冲突时挤掉最后放的非首标签；
    **文本消歧**——候选中出现重复文本时这几个点统一加 "M-DD " 日期前缀
    （统一加而不只给后者，保证宽度估算与最终文本一致）。
  - 顺带给均值线标签加了与峰值标注的同行避让（avg 逼近 max 时两条文字会叠进
    同一行，冲突时均值标签挪到线下方）。
  - 算法抽成不依赖 DOM 的纯函数（标签宽度按 mono 等宽估算），node 单测
    `TestAppJSUsageAxisLabels` 覆盖稀疏断档 / 末点挤掉 / 连续桶 / 单点四场景；
    另在真实浏览器做 DOM 矩形断言（全部 `text` 两两 `getBoundingClientRect`
    无相交）与跨天消歧渲染走查，零重叠。全项目另两处自绘 SVG（余额趋势折线图、
    二维码）无 x 轴刻度，不受同类问题影响。

## [1.20.0-panel] - 2026-11-10

**本版为上游对齐版**：原上游 `linguo2625469/workbuddy2api-panel` 已于 2026-10-21
停止维护，本仓无可合并上游。自本版起把 `misakano7545/workbuddy2api-panel`
作为**事实上的参照上游**（变动情报源 + 可借鉴实现），路线与 commit 归因表见
`docs/UPSTREAM-ALIGNMENT.md`。本轮完成 R1（安全底线）、R2（能力补齐）、
R3（运维手感）三阶段中的 5 项，2 项按文档标记延后。

### 新增

- **OpenAI Responses API 兼容层**（`POST /v1/responses`，`internal/server/responses.go`
  + `responses_response.go`）：此前本仓只支持 Chat Completions 与 Anthropic Messages，
  **Codex CLI 这类只认 Responses 协议的客户端整条路径走不通**——这是与头部同类项目
  最实质的一处能力缺口。
  - 实现策略与 Anthropic 兼容层完全同构：通过「转换型 ResponseWriter」把
    `chatCompletions` 的输出逐帧改写为 Responses 事件流，**不复制轮转与错误处置**，
    行为与 `/v1/chat/completions` 完全同源，不产生第二套调度逻辑。
  - 请求侧映射：`input` 支持字符串与消息数组；`instructions` → 首条 system；
    `max_output_tokens` → `max_tokens`；`reasoning.effort` → `reasoning_effort`；
    `function_call` / `function_call_output` 历史项 → Chat 的 `tool_calls` / `tool` 消息
    （Codex CLI 多轮工具会话会带）；`tool_choice` 归一成 Chat 嵌套形态。
  - 响应侧：`output` 项按 reasoning → message(output_text) → function_call 排序；
    `usage` 换成 Responses 口径（`input_tokens` / `output_tokens` /
    `input_tokens_details.cached_tokens` / `output_tokens_details.reasoning_tokens`）；
    `finish_reason=length` 标 `status: incomplete` + `incomplete_details`（客户端据此续读）。
  - 流式事件：`response.created` / `output_item.added` / `content_part.added` /
    `output_text.delta` / `output_text.done` / `content_part.done` / `output_item.done` /
    `response.completed`，工具调用另有 `function_call_arguments.delta/done`；
    结束发 `[DONE]`。上游一帧未出也会兜底发 created+completed，不让客户端挂住。
  - 明确边界：`previous_response_id` 忽略（网关无状态，客户端已在 input 带全量上下文）；
    内置工具（`web_search_preview` / `file_search` / `code_interpreter`）剥离后模型照常
    回答（能力降级而非报错）；自定义 function 工具正常透传。
  - 测试：`responses_test.go` 13 例（请求映射 / 内置工具剥离 / tool_choice 归一 /
    响应形状与 usage 字段名 / incomplete 标记 / 流式事件顺序 / 工具调用分片累计 /
    空流兜底 / 错误体形状）。
  - **真实上游端到端验证**（沙箱实例 :7874，17 账号）：非流式出
    `object=response` / `status=completed` / `text='正常'` / usage 三字段正确；
    流式 12 个事件、顺序合规、拼接文本正确、`[DONE]` 收尾。

### 新增

- **手动补跑排程**（`POST /admin/tasks/{name}/run`、`GET /admin/tasks`，
  `internal/server/admin_tasks.go`）：排程按整点跑，错过一次（进程重启、机器休眠、
  上游临时故障）就得等下一个整点。本端点让你立刻补跑一次，不必改配置或重启。
  - 支持 6 个任务：`checkin` / `activity` / `keepalive` / `travel` / `blackcat` / `streak`。
  - `POST` 立即回 **202**，任务在后台 goroutine 执行（补跑可能持续数分钟，不等）。
  - 同一任务并发触发回 **409**（避免重复打上游、签到类任务重复执行有副作用）。
  - 未知任务名回 404 并**列出全部已知任务**（运维不必翻源码猜）。
  - 后台 panic 被 recover 兜住并释放任务锁——否则一次补跑炸掉会带走整个进程，
    且锁不释放会让该任务永久 409。
  - `GET /admin/tasks` 列出任务与运行态，便于脚本先查再打。
- **管理操作审计**（`logging.admin_audit_path`，`internal/server/admin_audit.go`）：
  把管理写操作追加一行 JSONL，用于事后追责「谁在什么时候用哪把 key 干了什么、成没成」。
  - 与 `request_archive`（推理请求流水）是两个维度：后者记用量与耗时，本项记管理操作。
  - **缺省关闭**（空串 = 不启用，零行为变更）；开启只需配一个路径。
  - 只落 key 的 **sha256 前 4 字节指纹**，不可还原原文——审计文件常被收集备份，
    落明文等于把凭据泄漏到日志里。
  - **写失败不让请求失败**：审计是旁路，磁盘满/权限错只记日志，业务照常生效。
  - 挂在鉴权之内，匿名请求不落盘。
  - 已接入 `POST /admin/tasks/{name}/run`；可选 `reason` 字段（运维备注）会被记录，
    且请求体在 peek 后被完整恢复给下游。

### 修复

- **「思考吃光输出预算」导致的空回复（`internal/server/starved.go`）**：上游把
  reasoning 与正文字节算在**同一个** `max_tokens` 预算里，思考没有独立上限。客户端给
  偏小的预算时，思考独吞整份额度 → `finish_reason=length`、正文零字节、无 tool_calls，
  客户端看到「空回复」。本机实测（`cn:deepseek-v4.1-flash`）：`max_tokens` 100/200/300
  时正文全空，400 起时好时坏。
  - 救援动作 = **同一份额度、关掉思考重发一次**（`thinking.type=disabled` 并删掉
    `reasoning_effort`）。不放大客户端要的额度——超发是对客户端的语义违约，也会形成
    新的可判别形态；只把预算从思考手里拿回来。
  - 触发条件三条同时成立才救：`finish_reason` 为 `length` 或「思考完直接 stop」、
    正文为空、无 tool_calls。**有正文的截断是客户端额度语义的正常结果，不救**；
    有 tool_calls 的合法工具轮不救；`finish=stop` 且无思考（上游真给空回复）不救。
  - 安全边界：每请求最多重发一次；救援失败按**原结果**返回（不救援时行为与接线前
    完全一致）；`max_tokens < 16` 不救（key 探活场景）；只对 `deepseek` 系模型改写
    （其余模型上游不支持 `thinking.type=disabled` 关思考，不猜别的手段）；已
    `disabled` 的不救（成因不在思考，避免无限重发）。
  - 接入：`/v1/messages` 与 `/v1/responses` 的**非流式**分支。流式多段续写
    （`continue` / `narration` / `toolonly`）涉及读取器级改造，风险高，不在本轮范围
    （见 `docs/UPSTREAM-ALIGNMENT.md`）。
  - 真实上游验证：`max_tokens` 100/200/400/800 全部由「空回复+length」变为
    `content='OK'` + `finish=stop`；`max_tokens=32` 仍空（物理限制，正确行为——32 token
    即使关思考也写不出内容）。
  - 测试：`starved_test.go` 10 例（两类成因识别 / 5 种不该救的形态 / 改写正确性 /
    已 disabled 不重发 / 极小额度 / 非 deepseek / 畸形 body / 三别名 / 开关判断）。

### 安全

- **11140 风控连坐保护**（`internal/server/restrict.go`）：上游把「账号存在异常行为」
  （403 / code 11140 的 `request illegal` 与 `unusual activity`）判在**设备与出口**上，
  不是判在单个账号上。原处置是「禁用这个号、继续换下一个号」，一个请求能顺着轮转
  把池子挨个撞一遍（参照上游实测：一次任务 7 个号全封）。
  两道闸：① 命中即**就地停手不换号**；② 同一 15 分钟窗口内 ≥2 个**不同**账号被限 →
  判定连坐扫荡，全池暂停派发，期间请求返回 503 + `Retry-After` 快速失败，不再拿账号去试。
  配置 `upstream.restriction_hold_seconds`（默认 `1800`，显式 `0`/负数 = 关闭全池暂停，
  仍保留「命中即停手」）。状态在进程内、重启清零。
- **风控词表补 `unusual activity`**（`internal/upstream/classify.go`）：上游 11140 的第二种
  文案此前未收录，会漏判账号级风控。

### 性能

- **请求体热路径零分配字段扫描**（新增 `internal/jsonscan`）：线上 body 常 100~500KB，
  而网关对一个请求要做多次整树 `json.Unmarshal` 只为取一两个短串。新增扫描器一次遍历
  只解出被问到的字段，其余值按 JSON 语法跳过（零分配）。
  接入点：`session.ResolveConversationID`（会话粘性取 conversation_id）与
  `upstream.InjectPromptCacheKey`（判客户端是否已带 `prompt_cache_key`）。
  实测 200KB body：**5.7μs vs 195μs，约 34 倍**，单请求省约 190μs CPU。
  扫描器走不完（畸形 JSON / 顶层非对象）时返回 `Ok=false`，调用方**回落原整树解析**，
  语义零变化——由等价性测试锁死。

## [1.19.3-panel] - 2026-11-10

本版为**不安全绑定写保护版**：堵上「监听面暴露 + 未配 api_key」时局域网任意客户端可经
`/v1` 消耗账号积分、经 `/panel/api` 增删账号的缺口。**零 API 形状变更、零新增依赖**；
回环自用与已配 `api_key` 的部署行为完全不变（现有生产实例均属后者，升级无行为变化）。

### 安全

- **不安全绑定下的写保护**（`cmd/server/insecure_write_guard.go`）：监听地址**非回环**（`:8787` / `0.0.0.0:7863` 等）且 `api_key` 为空时，非幂等方法（POST/PUT/PATCH/DELETE）一律返回 **405** 并带 `Allow: GET, HEAD, OPTIONS`，正文提示设置 `api_key`；只读方法（GET/HEAD/OPTIONS）照常放行——局域网内面板可见、可看数据，但改不了，`/v1` 调用必须配 key。
  - 判定口径：`listen` 的 host 段为 `127.0.0.1` / `localhost` / `::1` / `[::1]` 视为回环，其余（含空 host 段的 `:7863`）视为非回环；`api_key` 仅含空白字符视同未设置。
  - `api_key` 一旦设置，守卫**完全旁路**，鉴权交回既有 `httpauth`（行为不变）。
  - 挂载点：`cmd/server/main.go` 的 `http.Server.Handler` 外层，先于路由与鉴权中间件生效。
- **Go 工具链升级**：`go.mod` 的 go directive 1.22.5 → 1.27.0（1.22 已出安全支持窗口；CI setup-go 走 `go-version-file` 自动跟随）。

### 新增

- **测试**：`cmd/server/insecure_write_guard_test.go` 新增 15 例行为钉子——回环四态（`127.0.0.1` / `localhost` / `[::1]` / `::1`）写方法放行、非回环四态（`:7863` / `:8787` / `0.0.0.0:8787`）写方法 405、只读三方法放行、空白 key 等价未设置、已配 key 时守卫旁路；并断言 405 响应的 `Allow` 头与提示正文。
- **CI**：新增 `.github/workflows/gitleaks.yml`（push / PR / 每周一定时扫描），防凭据误提交。

### 变更

- 版本号 `1.19.2-panel` → `1.19.3-panel`（`cmd/server/main.go` 的 `appVersion`）。
- `.gitignore` 白名单补 `!AGENTS.md`（根级 `AGENTS.md` 已强制跟踪入库）。
- 新增根级 `AGENTS.md`（项目级代理上下文：构建 / 测试命令、代码风格、发布纪律）。

## [1.19.2-panel] - 2026-11-04

本版为**账号池界面重构版**：把「账号池」从一张被 analytics 卡片挤出首屏、在 1440 就横向
溢出、每 5 秒丢失键盘焦点的页面，改成首屏可管理、表格可扫描、键盘可用、移动端可完成
核心动作的页面。**纯前端改动，零 Go 后端、零 API 形状变更、零新增依赖**。

> 本版同时**修复了版本号分叉**：`v1.19.1` 的 GitHub Release 二进制由 tag 前移生成，
> 其树不含本版账号池改动，导致生产上运行的 `1.19.1-panel` 与 Release 同名不同物。
> 从 `1.19.2` 起版本号重新能唯一标识产物。

### 修复

- **go-binaries CI 的 gofmt 门禁自 v1.19.0 起持续红（`internal/upstream/sanitize.go` 被判未格式化）**。
  根因：`sanitizeFeatures` 字符串切片的元素**同行注释列对齐**在 gofmt 各版本间宽度计算
  不同——go1.22（CI，`go.mod` 声明 go 1.22.5）期望注释单空格紧贴元素，go1.27（本机）
  期望对齐到最长元素列尾，同一文件无法同时满足两端，门禁红导致 build/publish 连带
  skip，v1.19.0 / v1.19.1 均未正常产出 GitHub Release。

  排查证据：GitHub `?ref=<HEAD>` 原始字节、干净 clone、主克隆三方 sha256 逐字节一致
  （排除文件被非幂等改写）；本机以 `GOTOOLCHAIN=go1.22.5` 下载官方 toolchain 复现，
  go1.22.5 `gofmt -d` 的输出与 CI 报错完全一致，go1.27 `gofmt -l` 为空——确认为纯
  gofmt 版本差异。

  修法：把 `sanitizeFeatures` 的 7 条同行注释改为元素上方的独立行注释（独立行注释在
  两个 gofmt 版本下排版一致），仅动注释与空白，46 处字符串字面量逐序比对无任何变化
  （该文件负责反探测串剥离，字面量改动会使请求 400）。

  连带动作：缺失的 v1.19.0 / v1.19.1 Release 通过 **tag 前移**强推重建 annotated tag 后
  由发布线自动生成，runner 侧标题回落为裸 tag 名的已知坑用 `gh release edit` 修正为
  「vX.Y.Z: 中文摘要」；v1.19.0 树还顺带修了 `payload_test.go` 一处相邻超长行
  行尾注释的对齐问题（同样只动注释）。

- **账号池首屏被观测卡片挤占**：到期卡展开后高 1048px、趋势卡 337px，两者都在账号表之前，
  表格起点实测 y=1672（@1000 高视口）。现 KPI 由 6 格收敛为 4 格（账号总数 / 可用 /
  需处理 / 积分余额），「需处理」与状态筛选共用 `accNeed()` 判据（两处各写一遍数字必然
  对不上）；到期列表移入 `#expVeil` 抽屉，首屏只留一个 44px 的 `#expRisk` chip（恒占位，
  无风险也显示「7 天内无到期」，不折叠以免数据到达时表格跳动）；`#trendBox` 移到表后并
  默认折叠，首次展开才拉数据。实测 1440×1000 首行由 1672 → **245**。
- **账号表横向溢出与行高失控**：9 列（含 3px mark 列）在 1440 容器内溢出 55px、1024 溢出
  449px、390 溢出 479px。现改 8 列 + `colgroup` + `table-layout:fixed`，账号列是唯一 auto
  且不再有 `max-width`；全列固定合计 634，减列档收掉用量列后固定 484。行高锁 56——旧实现
  被 reason / rateLimits 多行撑到 188。
- **轮询把键盘焦点打飞**：`renderAccounts` 每次 5s 轮询全量重建 `tbody`，聚焦后约 6.5 秒
  焦点掉回 BODY。现新增 `accSnap/accRestore`（按 uid + 动作复原焦点、勾选、滚动）与
  `pollPaused` 闸门——行菜单打开 / 批量执行中 / 弹窗打开 / 焦点在账号视图内时静默轮询直接
  跳过（不重绘就不会丢状态）。仅聚焦空搜索框不暂停。
- **账号表表头吸附失效**（既有缺陷）：`thead` 的 `sticky top` 原为 `var(--topbar-h)`，但滚动
  容器改为 `.tbl-wrap` 自身后该值让表头停在容器内 62px 处、上方留白让行透上来。`#accTable`
  单独覆盖为 `top:0`（基础 `.acc` 规则保留，模型表 / 任务表仍跟页面滚）。
- **浅色 `--warn` 对比度不达 AA**（既有缺陷）：`#9c6410` 在 `--warn-soft` 上仅 4.3:1，
  改为 `#8f5b0d`。
- **到期接口失败时仍显示「查询中」**：抽屉里会同时留着占位与错误，看的人分不清在查还是查挂了。
  现失败只显示错误，chip 文案改为「到期数据读取失败 · 重试」。
- **移除操作无撤销**：凭证进回收站后无法挽回。现 `remove` 成功后 toast 提供 8 秒「撤销」，
  调 `POST /panel/api/trash/{name}/restore`（文件名走 `encodeURIComponent`）；凭证入回收站
  失败时不给假撤销按钮。

### 变更

- **行内操作从 7–8 个收敛为 2 个**（主操作 + ⋯）。主操作文案恒为动词、状态由徽章承担，
  业务语义按 `accState()` 分流——`banned` 只给「查看详情」（上游风控封号，重登只会再失败
  一次），`session_dead` 给「重新登录」，已禁用给「解冻」。新增 `#accRowMenu` body 级单例
  菜单（fixed 定位、空间不足翻转、滚动/resize/Esc/外点即关、↑↓/Home/End 键盘契约）。
- **状态徽章改「形状 + 文字 + 颜色」三重编码**（circle/triangle/square/diamond 内联 SVG，
  `stroke=currentColor`），色弱可辨；异常行首格 3px 渐变取代 mark 列。
- **筛选扩为六态**（新增「需处理」，与 KPI 同源）+ **四档排序**（风险优先 / 积分最低 /
  最久未成功 / 错误最多，每级落到 uid 保证顺序稳定）+ 摘要 `N/17 · 已筛` + 一键清空。
- **新增批量操作**：勾选后出现 `#accBulk`，并发上限 2（刻意不用 `forEach` 全并发——会把
  健康号一起烧进冷却），`relogin` 账号跳过并计数（OAuth 一次只能开一个），带
  `role=progressbar` 进度与「停止」按钮（只停未出队账号，**不 abort 已发出的请求**——
  半完成的账号会停在中间状态而并发断言仍全绿）。结束文案「成功 N / 失败 M / 跳过 K」。
- **新增账号详情抽屉**：完整 UID + 复制、状态/原因、积分、四项用量、限流模型、标签、
  精确时间；原始英文错误只在这里完整展示，行内只留一行本地化短原因（`sanitizeAccReason`）。
- **响应式改用容器查询**（`@container acc`，895 / 687）而非视口断点——侧栏折叠后容器宽度
  与视口宽度不是一回事。侧栏折叠点 760 → 944（760 时 768 视口的表格容器只有 480，落在
  卡片档而非减列档）。≤640 顶栏锁 96、KPI 2×2 每格 52、chip 32、工具栏 88，5 个全局运维
  按钮收进「全部操作」菜单；卡片模式行改网格、状态/积分/最近成功进 `.card-meta`、
  主操作与 ⋯ 本体 44×44。
- **原生 `confirm()` 换站内弹窗**：账号池 4 处改用 `#confirmVeil`（复用 `showVeil` 拿到
  `role=dialog` + `aria-modal` + `inert` + 焦点陷阱，Esc 按「取消」处理）。
- **趋势线色改 `--chart-line`**：绿色在账号表里已专指「可用」，图表再借同一个绿会让
  「曲线在涨」看起来像「账号健康」，语义串台。

### 无障碍

补 `caption` + `#accCapN`、筛选框 `sr-only` label、行 `tabindex=0` 与完整 `aria-label`
（「第 N 行，账号 X，状态 Y，回车执行 Z」）、全选框 indeterminate 中间态、行内
Enter 执行主操作 / Space 勾选 / Shift+F10 开菜单 / ↑↓ 行间移动、统一 `:focus-visible`
2px 强调环。`app.js` 内联 `font-size` 字面量清零（11 处 → 全部 `--fs-*` 令牌）。

### 验证

- 沙箱 17 账号真实数据：1440×1000 首行 **245**、滚动容器 **785**（公式 1000−62−137−16）、
  横向溢出 **0**、行高全 **56**。
- `diff`（表宽 − 账号列宽）：1440 = **634**，1024 与 768 = **484**（±1 内）。
- 六宽（390/600/768/1024/1440）模式一致性全 true，即 `(thead display:none && tr
  display:grid) === (容器宽 < 688)`。
- 390：顶栏 96 / 导航 46 / 工具栏 88 / chip 32 / KPI 2×2；主操作与 ⋯ 本体 44×44。
- 批量并发：选 4 个可执行账号，`dataset.peak = 2` 且 fetch 实测峰值 = 2（双证）。
- 焦点保持：聚焦主操作后跨 6 秒轮询周期仍在同 uid / 同动作。
- 新增 `TestAppJSPollPaused`（8 条判据 + 反证：把空搜索框判据改成恒 true 立即变红）。
- `go build` / `go vet` / `go test ./...` 全绿（含 CI `-race` 作业），`logic_test.js`
  断言 60 → 105 条。

### 已知未覆盖

- **真实鼠标点击走查未执行**：开发宿主浏览器 `document.visibilityState === 'hidden'`，
  所有节点 `inViewport:false`，`cua.click` / Playwright 定位器 / DOM 节点三条通道均收不到
  事件。交互链路改由 DOM 事件派发断言验证；**需在有头环境补一次真实点击**。
- **390 首卡实测 356 而非设计目标的 340**：差额来自设计文档纵向预算未计入折叠后的导航条
  46px，属文档口径问题（未为凑数字压缩导航）。
- 回收站与任务中心仍有 4 处原生 `confirm()`，不在本次重构范围。

## [1.19.1-panel] - 2026-10-28

本版为**请求改写补丁**：修复 MCP 类客户端（ZCode 等）的工具定义触发上游 11133 的问题。

### 修复

- **tools schema 的 `$ref`/`$defs` 触发上游 11133 `model_param_invalid`**。
  背景：MCP 类客户端为压缩体积，会把重复的 schema 片段抽到 `$defs` 里、用
  `{"$ref":"#/$defs/X"}` 引用。WorkBuddy 上游对 `tools[].function.parameters` 做
  **扁平化校验、不解析 `$ref`**，命中即整体拒收 400 code=11133。

  实测对照（2026-10-14）：**保留 `$ref` 返 400、内联展开后 200，且与具体模型无关**
  （cn 域多个模型一致复现），属上游校验器能力边界而非模型差异。schema 级拒绝换账号无用，
  只能在发送前修。

  修法：新增 `derefToolSchemas`，在 `normalizeToolPatterns` **之前**把
  `#/$defs/X` 与 `#/definitions/X` 两类本地引用内联展开，并删除定义块。

### 刻意收窄的语义边界（都有测试钉住）

| 边界 | 理由 |
|---|---|
| 只解 `#/$defs/` 与 `#/definitions/` 两种**本地**引用 | 远程 `$ref`（`https://…`）需要网络，网关不能为一次改写去拉第三方资源 |
| 循环引用（A→B→A）**保留 `$ref` 原样**，只展开一层 | 内联会无限展开；宁可让上游照旧报 11133，也不能把请求体撑爆 |
| `maxDerefDepth = 16` 硬上限 | 仅靠引用链去重挡不住跨链指数展开——首版实现实测可把 8KB 请求体撑到 GB 级并 **stack overflow**（进程级崩溃）。16 层远超真实最深的 4 层 MCP schema |
| 只动 `tools` 子树 | `messages` 正文里出现的 `$ref` 字面量不碰 |
| 无 `$defs`/`$ref` 时零改动 | 出站报文逐字节不变 |
| 同一个定义被多处引用时深拷贝 | 共享指针会让后续 `delete $defs` 互相污染 |

### 顺序约束

`derefToolSchemas` 必须在 `normalizeToolPatterns` **之前**跑：`$defs` 里的片段同样可能
带 `\_` 非标转义（11129 的成因），反过来的话从 `$defs` 内联进来的 pattern 会漏掉归一化。

### 测试

新增 `TestDerefToolSchemas`（9 个子用例）：顶层 `$ref` 内联且 `$defs` 删除、嵌套属性
`$ref`、`definitions` 旧写法、循环引用保留 `$ref` 且不冗余嵌套、远程 `$ref` 不解析、
定义缺失保留原样、同一定义多处引用互不影响、裸 `parameters` 形态、无 `tools` 不 panic、
`messages` 正文 `$ref` 字面量不碰。

**红-绿反证**：去掉"已展开键不再遍历"的跳过逻辑后，循环引用用例立即失败（已恢复）。
`go test ./...` 全绿、`go vet` 无输出、`gofmt -l` 空。

### 部署

本版**未**部署到生产（A/B 两机）。升级流程与回滚见 HANDOFF §5。

## [1.19.0-panel] - 2026-10-26

本版为**加固、可观测与测试基线版**：在 `1.18.3` 之后累计的 59 个提交，涵盖一处进程级 P0 修复、三个 opt-in 的新运维开关、日志全面分级结构化，以及把测试从「能跑」推到「能反证」。全部新开关默认关闭或零行为变更，升级不改变现有部署的运行语义。

### 修复

- **P0：SSE 心跳与错误路径并发写 header map 导致进程 fatal**。`anthropicStreamWriter` 被当作 `ResponseWriter` 下传给 `chatCompletions`，其 `Header()` 直通底层 map 且不持锁；心跳在锁内改头 → 两个写者 → `fatal error: concurrent map writes`。这是**进程级 abort，不可 recover**，一旦触发整条网关退出。修法：`ensureSSEHeaders` 在 `headerWritten` 后直接返回、删除 `startWith` 的锁外调用、心跳改抓局部 stop channel。回归测试 `TestAnthropicHeartbeat` 可反证（回退修复立即失败）。
- **测试顺序依赖**：`dynamicModelsCache` 为包级全局，跨用例污染曾被误判成「偶发 flaky」。补 `resetDynamicModelsCache(t)` 并加 `-shuffle` 复跑。
- **面板频道分类**：任务失败行带 `WARN: `/`ERR: ` 前缀，会掉进 sys 频道而非任务频道。分类前先剥前缀。
- **`truncateStr` / `trunc` 切中文产生非法 UTF-8**：按字节硬切会把末尾字符切成半个（面板显示 `�`）。改为回退到最近的 rune 起点。
- **`autoActionIndex` 与 `autoActionFor` 口径不一致**：前者未 `TrimSpace`，带空白的 task_code 在一侧命中、另一侧当未知，导致排序打乱依赖链。
- **`stopHeartbeat` 只关 channel 不等协程退出**：`select` 在 ticker 与 stop 同时就绪时随机选分支，返回后心跳 goroutine 可能仍写一帧——`finish` 之后的调用方会与它并发访问同一个 writer。现加 `hbDone` 信号并等待退出。该缺陷由 CI 的 `-race` 作业在 `TestAnthropicHeartbeatNeverTouchesHeadersAfterFirstFrame` 上以 DATA RACE 形式暴露（读 `ResponseRecorder.Body` 时写者未停）。
- **gofmt 版本间行为不一致导致 CI 红**：`payload_test.go` 有一行使 `bs := string(byte(92))` 与超长字符串字面量同行，gofmt 1.22 会把行尾注释对齐到该行的字符列末，生成上千空格；gofmt 1.27 反而不认这种对齐，本地检查通过而 CI 失败。现把注释独立成行，消除对齐锚点。

### 新增

- **入站限流 `server.rate_limit_rps` / `rate_limit_burst`（默认 0 = 关闭）**：令牌桶按 **TCP 对端主机**划分，超限返回 429 + `Retry-After`（Anthropic 面为 `rate_limit_error`）。豁免 `/status` 与 `/healthz`——监控探活被限流会被误判成服务挂了。**刻意不用 `X-Forwarded-For`**：该头客户端可任意伪造，按它限流等于每请求换一个假 IP 拿无限额度。
- **请求体上限 `server.max_body_mb`（默认 0 = 不限制）**：超限请求在读 body 前被拒（413 / `request_too_large`），不消耗选号与上游配额。
- **诊断监听 `server.debug_addr`（默认空 = 关闭）**：pprof + 低基数 `/metrics`，**独立端口**而非挂主 mux。pprof 无鉴权且 `profile` 能导出 heap（含请求体与账号 token），主端口通常绑 `0.0.0.0`；回归测试 `TestMainMuxHasNoDebugEndpoints` 钉住这一点。
- **出站元数据剥除 `features.strip_tool_metadata`（默认 false）**：剥除 tool-call 块里的 `metaData`（traceId / traceparent / baggage 等约 20 个纯观测字段），实测 39 个 tool-call 约省 55–70KB。只删 `tool.metaData` / `result.metaData`，其余字段不动；关闭时出站报文逐字节不变。
- **上游 requestId 与本地 rid 同列落台账**：新增 `Error.RequestID`、`ParseUpstreamRequestID`（识别三种形态）与 `reqlog.Event.upstream_request_id`，排障时本地上游两侧 ID 不再脱节。
- **状态快照单调 `revision`**：`RestoreFromSnapshot` 改以 `revision` 为主判据（两侧可比且不等取大者 / 相等取本地 / 一侧为 0 回落 mtime）。解决「三源（内存 / state.json / 对账快照）择新」在多实例下靠 mtime 判定的不可靠问题，旧文件行为不变。
- **`internal/logx` 分级日志门面**：保形 slog Handler——时间戳仍由 log 包 flags 打、级别写成 `WARN: `/`ERR: ` 前缀（**不写 `level=`**）、结构化属性以 ` k=v` 追加行尾。全仓 255 处 `log.Printf` 迁完，分级实测 **Infof 129 / Warnf 105 / Errorf 21**。**为什么不能直接换 `slog.TextHandler`**：它输出 `time=… level=… msg=…`，而面板 `tsPrefixRe` 只认 log 包默认前缀、任务频道靠行首匹配——直接换会让日志视图静默丢时间戳与任务筛选（不报错、只是难用）。
- **面板字号收敛为 6 档语义令牌**（`--fs-xs/sm/base/md/lg/num`），账号表表头吸附（`--topbar-h`）。
- **弹窗打开时给主容器加 `inert`**：读屏不再能浏览遮罩背后的内容。
- **CI 增加 `-race` 作业**（pool/server/scheduler 三包，首轮 `continue-on-error` 观察态）。

### 变更

- **上游错误类别 → HTTP 状态码收敛为单一映射表**（`errmap.go`）：此前散在 `handler_chat.go` 内 6 处，改一处必漏五处。附「每个 ErrKind 都必须表态」的完整性测试。
- **`client.go`（2580 行）按职责拆 6 文件**、**`handler.go`（1962 行）按端点族拆 5 文件**：均为纯搬运，用「符号集合 + 行多重集」双机械校验（154 / 47 个声明零缺失、行丢失 0）。
- **全仓 gofmt + `.gitattributes` 固定 LF + CI 加 gofmt 门禁**：此前本地 gofmt 会因 CRLF 误报 100+ 文件，本地与 CI 判定不一致。

### 测试

- `go test ./...` 26 包全绿，**约 10 秒**；`internal/panel` 覆盖率 **33.0% → 49.4%**。
- 14 处测试不再打真实网络（改毒桩 + `calls == 0` 这类更强断言）；`TestMain` 补 `rotateBackoffBase = 0`，server 包 11.3s → 0.7s；scheduler 单条 12.01s → 0.02s（`SetBillingRetryDelayForTest` 注入点）。
- 任务中心测试从零推到覆盖：读取/回读路径 19 子用例、四个动作 13 子用例、本轮再补 20 个 Test / 约 60 子用例（mp 闭环、专家链、`runAutoAll`、两个 handler）。**每处关键断言都做过反证**（回退修复确认用例变红）。
- 前端纯函数层抽为 `internal/panel/logic.js`（14 个函数），`logic_test.js` 60 条零依赖断言 + 3 处反证；`TestLogicJSNeedsNoDOM` 拦住往纯函数层塞 DOM 调用。

### 验证

- `go build ./... && go vet ./... && gofmt -l ./cmd ./internal && go test ./... -count=1` 全部通过。
- 面板无障碍：对比度达 WCAG AA、57 处 `<th scope>`、弹窗 ARIA + 焦点管理、浅色 FOUC 消除。

## [1.18.3-panel] - 2026-10-24

本版为**账号池排版清理**：集中处理账号池页肉眼可见的对齐与间距问题（用户截图反馈批）。

### 修复

- **账号池头部工具栏高矮不齐**：搜索框与「全部状态 / 全部标签」下拉此前是全尺寸控件（约 35px），右侧「全部签到 / 旅行巡检 / 活跃上报 / 全部保活」等 `.xs` 按钮是紧凑规格（约 27px），同一栏两种高度。现统一紧凑规格——新增 `input.xs`（与 `select.xs` / `button.xs` 同款），账号池两个筛选下拉改挂 `xs` 类；`select.xs` 上下内边距各补 1px（select 内容盒由原生选项行高决定，同字号下比 button/input 矮 2px），三种控件实测严格同高（27.7px，偏差 0）。
- **工具栏间距混乱**：搜索框/下拉的 inline `margin-right:6px` 叠加 flex `gap:12px` 造成 12/18px 混用；空的 `#accNote` 还占一个 gap 位，「全部标签」与「全部签到」之间凭空多出一截。现移除 inline margin 统一走 gap（实测相邻控件间距全部 12px），并加 `#accNote:empty { display:none }`。
- **窄屏头部工具栏被裁切（功能性缺陷）**：860px 断点只对表格列做了降级，账号池卡片头部工具栏没有换行能力，窄屏下搜索/筛选/批量按钮整排被 `.box` 的 `overflow:hidden` 裁掉——实测 820px 视口溢出 319px，「全部保活」「探测死号」不可点。现给 `#view-accounts .box > header` 加 `flex-wrap`（与用量/日志页头部同做法），复测溢出 0、全部按钮可见可点。
- **回收站弹窗 footer 按钮一高一矮**：「清空回收站」是 `xs`、「关闭」是默认尺寸，同排不齐；「关闭」统一为 `xs`。
- **操作列竖向错位（用户复验反馈）**：行内按钮此前右对齐（`justify-content: flex-end`），而行与行的按钮集合不同（普通行多「暂停选号」「禁用」、待重盛行「重登 + 解冻」、封号行仅「解冻」），右对齐让「签到」的起始 x 逐行漂移最多约 80px，竖看整列错位。现改为**左对齐**：签到 / 余额 / 任务 / 标签 / 变体按钮（重登·解冻·恢复选号·暂停选号）各占稳定竖列（实测左缘逐行偏差 0）；「移除」用 `margin-left: auto` 单独钉在本列最右（右缘逐行偏差 0，破坏性操作位置固定且与其余按钮自然分隔）。
- **余额趋势 footer 数字对齐**：底部「区间 X ~ Y 分 · N 个小时点」统计行补 `font-variant-numeric: tabular-nums`。

### 验证

- `go test ./... -count=1` 全绿（含 internal/panel 的 id 唯一性 / JS 语法 / 无内联脚本 / 安全测试）。
- UI 可编程 DOM 断言（chrome-devtools，隔离实例 + mock 数据）：宽屏 1920px 下工具栏 7 控件高度偏差 0、垂直中线偏差 0、相邻间距全 12px、单行排布；操作列五类行（可用 / 待重登 / 封号 / 已暂停 / 冷却中）签到·余额·任务·标签·变体槽左缘逐行偏差 0、移除右缘逐行偏差 0、全部单行；趋势 footer 左右贴边距 17px、中段居中；820px 窄屏头部溢出 0；回收站/积分构成页 `xs` 控件与按钮同高；明暗两主题均核对。

## [1.18.2-panel] - 2026-10-24

本版为**面板体验小件与默认值防线**：审查留档项的按需收尾批（评估结论：其余留档项在当前规模下收益不抵回归风险，明确搁置）。

### 新增

- **Esc 关闭弹窗**：全部 8 个 veil 弹窗支持 Esc 关闭——有清理逻辑的（添加账号/重登/任务）注册专属 close 函数（定时器/轮询随关随清），其余默认收起；`keyVeil` 带 `data-lock`（鉴权锁，密钥未填不能误关）。注册表置顶声明（中段注册调用先执行，const 声明在后会 TDZ——面板冒烟测试当场抓到，已修正）。
- **默认值对账快照测试**（`TestDefaultSnapshotGolden`）：`Default()` 经 normalize 的完整配置与 `testdata/default_snapshot.json` 逐行比对，任何默认值变化/新增字段都会红并指出具体行——更新时强制对照检查 normalize() 同字段兜底（Default 写了、normalize 漏改 = 面板保存一次就触发分支漂移，这正是审查发现的漂移窗口）。已做变异验证（改 jitter 默认值 → 测试红并精确定位）。
- **窄屏列优先级降级**（≤860px）：账号表隐藏 成功失败/在途/用量 列、请求记录表隐藏 IP/UA/Token/积分/请求ID 列，保留核心列；替代横向滚动。作用域限定 `#accTable`/`.acc.req`（不误伤模型/积分页表格）。

### 变更

- **`--ink-3` 对比度调整**：深色 `#6b7488 → #85909f`、浅色 `#8b93a5 → #6f7889`——该色大量用于 11.5-12.5px 小字，原对比度 3.8:1 / 3.1:1 低于 WCAG AA（4.5:1），各调一档。

### 验证

- `go test ./... -count=1` 全绿；UI 真实键盘走查（chrome-devtools）：Esc 关闭回收站/添加账号弹窗（含清理路径）、keyVeil 抗 Esc、800px 窄屏 5/6/7 列隐藏且账号/状态列保留、新对比度色值实测生效。

### 搁置决策（留档）

审查清单其余项经评估明确搁置：body 解析收敛 + handler 拆分（按需：等延迟体感或下次动 handler）、每帧双份解析（无体感）、usage 时区（Docker 化才需要）、client.go 文件拆分（纯组织）、autotask 表驱动（下次新增任务时顺手）、前端架构收敛（风险>收益）、RWMutex 改造（不成比例）。

## [1.18.1-panel] - 2026-10-24

本版为**安全加固与可观测**：全面代码审查第二批落地——安全三件、可观测三组、噪声治理三处、性能尾巴与前端体验批。

### 安全

- **`/status` 未配 key 脱敏**：`api_key` 为空（未启用鉴权）时不再透出 accounts 全量列表（uid/昵称/模型成本台账此前对任何能连到端口的人可见）；计数汇总保留（负载均衡/探活够用）。已配 key 的部署不变。
- **dump 目录 7 天保留清理**：dump 文件含完整用户提示词与上游响应，无限期留存既是磁盘增长点也是敏感数据留存风险。按文件名时间戳前缀清理（启动即清 + 每日一次），无时间戳前缀的文件不动。
- **入站透传头白名单**：`X-Conversation-Request-ID` / `X-Trace-ID` 此前任意串原样出站——既是非官方指纹，异常值（超长/控制字符）还可能让每次出站变 transport error 触发无谓轮转罚号。现过 `sanitizePassthroughHeader`（8-128 可打印 ASCII），不合法丢弃走网关生成路径。

### 新增（可观测，/status 新字段）

- **`guards`**：积分保底与每日限额护栏在选号主路径的拦截命中计数（此前完全静默——触发多少次面板与 /status 均不可见，审查发现的盲区）。
- **`persist_health`**：state.json 落盘健康（最近成功 Unix 秒 + 最近错误串）；持续落盘失败此前只活在节流日志里，面板无感。
- **`keepalive`**：smart 开关 / 阈值天数 / 退避表规模（`GetKeepaliveStats` 闭包注入，server 与 scheduler 保持解耦）。

### 修复（运维体验）

- **`fallback_earliest_expiry` WARN 节流 5 分钟一条**：池降级期（全池冷却+持续流量）每条 chat 请求一行的刷屏形态；状态本身经计数与 /status 可见。
- **probe 死号逐号「仍失效」行删除**：收尾已有「本小时探测 N 个死号」汇总行，长期全失效时逐号行是固定噪声。
- **`checkinAll` 日志文案更正**：旅行早已剥离独立排程，不再「含猫猫旅行」。
- **`restartRequiredFields` 恒返回全清单改为 `restartRequiredDiff` 逐字段比较**：只列真正变化的装配期字段（此前改一个热生效项也被告知十几项要重启，提示被稀释成噪声）；顺带补漏 `prompt.mode/file`、`upstream.client_version/cli_version/client_name/device_token*/dump_dir`。

### 性能

- **reqlog read 按文件日期倒序早停**：面板轮询此前每次全量解析所有归档文件（上限 100MB/7 天）后才截断 limit；现凑满 limit 且剩余文件日期均早于已见最早事件时停止。调试中发现归档文件名日期是 `2006-01-02` 连字符格式——首版按 `YYYYMMDD` 解析失败返回零值，零值 `Before` 恒真导致误早停丢数据（既有测试抓住），解析失败现按「不多停」兜底双保险。
- **reqlog stats 30s 缓存**：磁盘统计（Files/Bytes）此前每次 5s 轮询都 ReadDir+逐文件 Info；实时字段（dropped/lastError）不缓存。
- usage `SnapshotWindow` 锁内窗口过滤**评估后放弃**：桶键是复合 scope（`h:`/`d:` 前缀 + 小时/天双粒度），简单字典序过滤会错——留档待专项设计。

### 前端

- **轮询离线指示**：后端不可达时此前界面仍显示上次的「服务正常」（轮询静默吞错）；连续 2 次失败后 navPulse 转红并显示「连接断开（上次成功 N 秒前）」，恢复自动回归。
- **批量按钮防双击**：五个批量任务按钮接入 `busyBtn` 包装（点击禁用 + 进行中文案），此前双击即重复 POST。
- **弹窗自动关闭定时器句柄管理**：添加账号 / 重登的 1600ms 自动关闭此前不保存句柄——期间手动关闭再重开会杯旧定时器误关新弹窗。
- **localStorage 安全包装**（`lsGet`/`lsSet`）：隐私模式/禁用存储的浏览器此前顶层裸访问抛 SecurityError 中断整份脚本（面板整体白屏）。
- **toast 容器 `role="status" aria-live="polite"`**：屏幕阅读器可感知成功/失败反馈。

### 验证

- `go test ./... -count=1` 全绿（25 包，含 /status 脱敏语义新用例）；`node --check` 与前端断言通过。

## [1.18.0-panel] - 2026-10-24

本版为**正确性与热路径加固**：全面代码审查（后端核心链路 / 支撑模块 / 前端单文件三路并行）后的第一批落地——P0 全部正确性问题 + P1 局部性能三项。

### 修复（正确性）

- **SSE 写出竞态补齐**（最严重，1.16.1 引入）：注释行透传与 `[DONE]` 收尾此前未走 `wmu` 互斥，与心跳 goroutine 并发写同一 ResponseWriter 是数据竞争；Anthropic 路径下 w 是 `anthropicStreamWriter`，并发 `Write` 同时 append 共享 buf 直接踩内存。
- **`data:` 无空格形态**：SSE 规范允许 `data:` 后不带空格——此前该形态落入注释分支原样透传（绕过白名单、不计帧数），随后被误判空流补写伪造 error 帧（正文+假错误并发给客户端）。
- **双层心跳抑制**：`upstream.heartbeatSuppressor` 约定接口——anthropicStreamWriter 实现后 StreamHint 层不再起心跳 goroutine（其 `: ping` 写给转换 writer 会被丢弃，纯白跑且徒增并发面）。
- **`chatPaths` 空集兜底 panic → 防御性 error**：生产请求路径不得断连。
- **web_search 多轮观测累加**：trace.stat 此前被每轮覆盖，归档只反映最后一轮（前几轮 token/credit/attempts 丢失）。
- **state 落盘改锁外 IO**：saveLocked（持锁 Marshal+fsync+rename）拆为 persistState——磁盘被实时扫描拖慢时不再阻塞选号与状态查询（credithistory 死锁同款残留的最后清理）；写盘失败 dirty 复位自动重试。
- **账号删除清理趋势历史**：Remove/SyncToDir 顺带清 creditHist——30 天裁剪只发生在该号下一次采样，已删号永不采样、点位无限滞留。
- **余额轮询齐射**：RunBalanceRefreshNow 加 semaphore=4 并发上限 + 号间 200-600ms 随机延迟（M5 抖动消了任务时点齐射，漏了轮询内齐射）。
- **探活可取消 + 异步**：不可取消的 time.Sleep 同步阻塞余额刷新循环与保活退避重试（死号多时一探几分钟）。
- **抖动键加任务种类**：默认配置签到与旅行同为 [9,21] 点，共用 uid|day 键时同号两任务同秒双请求——「每号双请求齐射」特征未消净。
- **备份时点 CST**：UTC 容器上 backup.hour=3 此前按宿主本地时判，实际 CST 11 点才跑。
- **前端 3 处回落值补 esc**（日志频道/队列状态/fmtClock 失败原样返回）+ 两处授权页 `open()` 加 `'noopener'`（window.open 不享受隐式 noopener，授权页可拿 window.opener）。

### 性能

- overview 轮询消第二次全池 List 深拷贝（tagsByUID 复用已取快照）。
- reqlog.Record 头插改尾插（O(1) 摊销，此前每请求搬移 ~100 条×~200B）；读侧反转保持 JSON 契约。
- Classify 四组 marker 循环改 init 预计算小写表（错误风暴下每路径重算 ToLower 的纯浪费消除）。

### 审查留档（后续迭代）

- **v1.18.x 候选**（见 HANDOFF §4）：body 每请求 5+ 次全量 JSON 解析的收敛（与 chatCompletions 拆分一起做）、出站每轮转 3 个 parse+marshal 周期、每帧双份 JSON 解析；usage 时区统一 CST（涉存量桶键迁移，单独评估）；/status 在 api_key 为空时的账号拓扑脱敏；dump 目录保留策略；护栏触达率/保活退避水位/抖动分布的可观测透出。
- **P2 重构清单**：chatCompletions 868 行拆五块（六个 fail-fast 4xx 分支是同一模板 5 份复制）、client.go 2553 行按域拆五文件、autotask 双口径三处散落收敛、config Default/normalize 双写漂移、前端 30 个全局变量与双授权流重复。

### 验证

- `go test ./... -count=1` 全绿（25 包）；`go build` / `go vet` 干净；`node --check` 与前端断言通过。

## [1.17.1-panel] - 2026-10-24

本版为**出厂默认配置对齐**：把 A 机生产验证过的运维值固化为 `Default()` 出厂默认与 `config.example.json` 参考配置（「默认是否最优」评估的落地）。

### 变更（⚠ 默认值变更，升级即生效于「未显式配置」的部署）

- **`schedule.keepalive_mode` 出厂默认 `daily` → `smart`**：RT 恒 60 天滚动，每日全量强刷 ≈97% 冗余且构成齐射特征（10-23 批量吊销的可疑形态）。未显式配置的部署升级后自动进入 smart（只刷 14 天内临期号）；显式 `"daily"` 可回退。normalize 的非法值回落同步对齐出厂默认。
- **`schedule.balance_refresh_minutes` 出厂默认 `5` → `10`**：小时级趋势粒度下 5 分钟过度采样，上游可见调用频率减半。未显式配置的部署升级后生效。
- **`pool.credit_floor` 出厂默认 `0` → `150`**：每号永远留够免费模型额度，防收费模型打穿后 402 硬冷却连免费都不可用。**未显式配置的部署升级后保底从关闭变为开启**——不想要请显式 `"credit_floor": 0`。已显式配置的部署（如 A 机 150）无变化。

### 显式说明

- `prompt.mode` 出厂默认本就是 `passthrough`（对齐上游），与生产一致，不变。
- 其余全部配置项（任务时点 / 抖动 / 冷却熔断参数 / sticky / backup / trash / notify / strict_lease）与生产生效值一致，未动。
- **A 机生产无需升级**（三项已显式配置为相同值，1.17.1 无其他行为变化）。

### 验证

- `go test ./... -count=1` 全绿（25 包）；`TestCreditFloorDefault` / `TestBalanceRefreshDefaults` 随默认值更新（含显式回退用例：5 分钟 / 0 保底仍合法）。
- `config.example.json` 三值对齐。

## [1.17.0-panel] - 2026-10-24

本版为**路由与护栏能力版**（对标 `ardeyouxipianyi/workbuddy2api-hub` 与同源上游 `misakano7545/workbuddy2api-panel` 的 P1 清单，落地四项；一项依赖上游接口实测顺延）。

### 新增

- **模型降级路由 `pool.model_fallback`**（misakano PR #52 同语义）：请求模型在 6004 模型级限流时改用配置的等价模型继续服务。两个触发点——①上游 6004 响应后：冷却按**原模型**记账，**同账号**换等价模型重试（降级是换模型不是换号）；②选不到号兜底：全池该模型都在冷却时先降级再报 503（否则最需要的场景走不到降级）。`curModel`（实际用途）与 `bareModel`（冷却记账）分离——误记等价模型会把降级目标也冷却掉；`fallbackTried` 防 A→B→A 循环；降级不写持久状态，冷却到期自动回原模型。热生效。测试 4 例（同账号重试+冷却归属 / 兜底 / 防循环 / 未配置零回归）。
- **每日限额护栏三件套**（hub 同语义精简版）：`pool.daily_token_limit`（单号当日 token 总量达限不接单）/ `pool.daily_credit_limit`（当日积分消耗达限只接免费模型）/ `pool.model_daily_token_limit`（单模型当日 token 达限只拦该模型）。计数按 CST 日键随请求记账（失败尝试不计），**跨日自动清零解封**（无需定时任务）；随 state.json 持久化（重启不重置）；选号三路径（普通轮换 / 粘性 / 全冷却兜底）统一生效，免费/付费判定与「积分保底」同口径（实测台账优先、目录倍率兜底、未知放行）。热生效。测试 3 例。
- **余额趋势视图**（misakano PR #49 同方向轻量自实现）：`SetCreditsDetailed` 按小时桶采样（同桶覆盖、30 天窗口），独立文件 `data/credits-history.json`（safefile 原子写、不进 state.json 关键路径）；面板账号池新增「余额趋势」box——全池积分总和 SVG 曲线（区间/点数/起止标注、悬停看每小时值），前端 5 分钟缓存。**锁纪律**：采样只改内存 + 原子脏标记，落盘由 flusher 周期（5 分钟节流）与 Close 兜底在**锁外**执行——实测持锁写盘与 flusher 的 saveLocked 互撞放大等待（死锁形态），教训已注释。测试 2 例。
- **会员档位显示**（hub #621 同语义）：新增 `upstream.UserResourceSummary`（get-user-resource-summary 双路径，解析宽松——`IsPaidUser`/`SubscriptionPackageName` 任意嵌套层级大小写不敏感）；余额刷新循环内顺带拉取（**CST 一天一次**节流，避免高频轮询成为上游可观测特征），失败保留旧值不写结论；面板账号行昵称旁胶囊（paid = 套餐名、free = Free、未读不显示）。测试 1 例。

### 顺延（v1.17.1 待办）

- **模型目录动态同步上游 /v3/config**：依赖对上游接口响应形态的实测验证（宣告字段与风控指纹关联，不可盲并），单独迭代。

### 验证

- **单测**：`go test ./... -count=1` 全绿（25 包），新增 10 测试例（fallback 4 / 护栏 3 / 趋势 2 / 档位 1）。
- **构建**：`go build ./...` / `go vet ./...` 干净；`node --check` 与前端断言通过。
- 配置增量：`pool.model_fallback` / `pool.daily_token_limit` / `pool.daily_credit_limit` / `pool.model_daily_token_limit`（均热生效，`config.example.json` 同步）。

## [1.16.1-panel] - 2026-10-24

本版为**流式稳定性加固**：对标 `ardeyouxipianyi/workbuddy2api-hub`（v1.7.33）与同源上游 `misakano7545/workbuddy2api-panel` 后的精选迭代，只取四项小成本高收益修复；两项核对确认我方已有防护（记录结论防未来回归），一项核对发现 hub 修的能力我方早已具备。

### 新增

- **SSE 空闲心跳（OpenAI 路径）**：长思考模型（hy3 / deepseek-v4-pro 等）推理 30 秒+无输出时，客户端或中间代理会因读超时断连（表现为「对话中途断开」）。`upstream.StreamHint` 起旁路 goroutine，距上一次写出超过 15 秒即写一条 SSE 注释帧 `: ping\n\n`——SSE 规范保留语法，EventSource / OpenAI SDK 的解析器一律忽略，仅保活链路。写侧经 mutex 与主循环互斥（注释帧原子完整不撕裂）；帧密集流跳过 tick（`lastWriteAt` 判定，不给活跃流加噪音）；客户端已断连时写失败静默（主循环下一次写正常走断连处置）。
- **SSE 空闲心跳（Anthropic 路径）**：`/v1/messages` 流式经 `anthropicStreamWriter` 翻译，StreamHint 的注释帧会被其 `handleFrame` 丢弃（不带 `data: ` 前缀，到不了客户端）——故心跳必须由本层发：首帧写出后每 15 秒发一条 Anthropic 官方 `ping` 事件（SDK 规范忽略），`event()` 经 mutex 与心跳互斥，`finish()` 停止。zCode / Claude Code 的长推理会话不再中途掉线。

### 修复

- **流式 chunk id 整流统一**（hub #607 口径）：issue #35 已兜「缺 id 补哨兵」，但**带不同 id 的帧保留原样**——上游确有流内 id 漂移的实测形态，客户端按 chunk id 管理流状态时 id 变化会让界面卡在「生成中」。改为首帧捕获 id 后全帧强制覆写统一（OpenAI 流式规范：一条响应一个 id）；error 帧走 writeRaw 原样透传不受影响。
- **签到幂等误判回归钉子**（hub #596 教训）：hub 实测上游 `200 + code 10001「请求处理中，请勿重复操作」`曾被判成签到成功。核对结论：我方 `IsAlreadyCheckin` 的 markers 只有「已签到 / already」两类真实幂等文案，**无此 bug**——补 6 断言回归测试钉住（失败回执 / 限流文案 / 幂等正例 / 网络层错误四类边界），防未来 markers 漂移。

### 对标核对结论（不开发，记录防重复调研）

- **模型冷却窗口跨重启恢复**（hub #638）：我方 `modelCooldowns` 自 1.15.6 起已持久化进 `state.json`，恢复时惰性过滤过期条目 + safefile 原子写 + `.bak` 回退 + `pool_test`「survive reload」覆盖——hub 修的正是我方已有能力，零缺口。

### 验证

- **单测**：`go test ./... -count=1` 全绿（25 包）。新增 `internal/upstream/sse_heartbeat_test`（id 整流 / 慢流心跳 / 活跃流无心跳 3 例）、`internal/server/anthropic_ping_test`（ping 事件与 finish 停止 / 高频事件与心跳并发不撕裂 2 例）、`checkin_retry_test` 追加回执判定 1 例。
- 发布物与 v1.16.0 同流程：版本常量 `1.16.1-panel`、tag `v1.16.1`、CI 五平台产物。

## [1.16.0-panel] - 2026-10-24

本版为**会话失效恢复与防复发**：针对 1.15.7 实案（2026-10-23 六账号 RT 链被上游批量吊销、只能人工重登、死号混在普通禁用里不可辨识、无任何告警）的系统性治理，按「可见 → 恢复 → 防复发」三层布防（设计文档 `docs/DESIGN-v1.16.0.md`）。

**触发背景**：2026-10-24 会话复查——生产 `state.json` 中 7 个禁用号（6 个 `12153 session dead` + 1 个 `11140 banned`）在面板「积分到期提醒」上持续显示「查询失败：upstream session_dead (http 401)」，用户每天点「刷签」保活却无效。根因复核：①「签到」按钮只领积分不刷 token；②禁用号被所有保号任务跳过；③RT 链已被上游吊销（refresh 端点回 `code=12153 invalid_grant`），任何刷新/保活/重导 JSON 都救不回来；④批量吊销的最可疑诱因是「整点齐射刷新 + 同批凭证外部执行体双花」。

### 新增

- **死号分组与一键重登（M1）**：`pool.Status` 新增 `dead_kind` 派生字段（`session_dead` / `banned`，分类收口 `deadKindOf`，前端不猜 reason 字符串）；导出 `pool.IsSessionDeadReason` / `IsBannedReason` 供告警与探活复用。账号池新增状态筛选（待重登/封号 vs 可用正常）；死号行显示醒目「待重登」（session_dead）/「上游封号」（banned）标签，session_dead 行内挂「重登」按钮 → `#reloginVeil` 弹窗**复用现有设备授权流**（loginPoll 成功后 SaveAtomic 覆盖同 uid 凭证 + `Pool.Add` upsert + `Pool.Revive` 全清复活，后端零新增端点）；处理「登成另一个账号」边界提示与 15 分钟授权会话过期重试。
- **批量判死实时告警（M2，`internal/alert`）**：`pool.SetOnDisabled` 禁用 hook（`disableLocked` 末尾锁外 goroutine 触发，全部禁用路径单一收口）→ `alert.Manager`：窗口内（默认 10 分钟）distinct uid 判死数达阈值（默认 3）即 ① 面板 `#killBox` 横幅（`overview.mass_kill`，**无冷却**——事件老化自然消失）② webhook 外发（`event=mass_session_dead`，默认冷却 30 分钟，失败重试 1 次静默，不影响横幅）。只统计会话失效类禁用（banned / 人工禁用不计入）。配置 `notify` 段（webhook_url / mass_kill_accounts / mass_kill_window_minutes / cooldown_minutes）热生效。
- **亚健康可视化（M3）**：`session_dead_fails` API 此前已透出但前端未渲染——账号池状态列补 `session n/3` 橙色角标（连续判死进度，满 3 自动禁用；保活/请求成功即清零），赶在满阈前人工干预。
- **RT 轮换审计与外部双花检测（M6，`internal/rotaudit`）**：`upstream.Client` 的 `RefreshToken`/`RefreshTokenIfNeeded` 加 `source` 参数（keepalive/chat/balance/signin 五调用点），新增 `RotationObserver`——**仅 leader 记录**（等待者/60s 宽限复用不重复），RT 以 sha256 前 8 位指纹落 JSONL（按天切、保留 7 天、host/pid 自证，不落明文）。启动以池内当前 RT 播种基准；此后任何一次刷新的旧指纹 ≠ 基准 = **本进程之外有执行体在消费该账号的 RT**（另一台机器的部署副本 / 独立 signin.sh 进程）——ERROR 日志 + webhook（`event=external_token_rotation`，独立冷却）+ 横幅「凭证双活」行（`overview.external_rotations`，**任意数量即显示**，不凑阈值）。重登成功经 `OnLoginRotate` 回调重置基准，不误报。
- **auths 目录租约锁（M4，`internal/authlease`）**：`auths/.lease.json` 租约（30s 心跳 / 90s 新鲜阈值），防「同一 auths 目录被两个执行体同时挂载」。异机新鲜租约 + `auths.strict_lease=true`（默认）→ ERROR 拒绝启动；false 降级 WARN 放行（逃生门）。同机租约（崩溃残留/双进程）只 WARN 接管——保护计划任务重启路径，同机双进程由 M6 轮换审计兜底。文件名不匹配 `auth.LoadDir` 的 `workbuddy*.json` glob，零回归。
- **死号探活（M8）**：`schedule.probe_dead_hours`（默认空 = 关闭）定时 + `POST /panel/api/probe_dead_all` 手动触发，对 session_dead 类禁用号 refresh 探测（**banned 不探**；号间随机 5–11s）：成功即 `ReviveDisabled` + 落盘 + WARN + webhook（`event=dead_recovered`）——捕捉上游误吊销解除的恢复窗口；失败静默不计数。默认关闭（探死请求本身是上游可观测特征），手动按钮仅在存在死号时显示。

### 变更

- **保号任务时点抖动（M5）**：定时五类任务（签到/旅行/活跃/保活/夜猫子）每号按 `fnv32(uid|CST日期)` 分散到 `[0, jitter_minutes)`（默认 20 分钟，0 = 关闭回到齐射）执行，消除「17 号 22:00:00 同一秒齐射 refresh」的批量风控特征；偏移同号同日稳定、跨号分散、跨日轮换；等待可被 ctx 取消（优雅停机）；**面板手动按钮不受影响**（运维语义是"现在就做"）。签到/保活/旅行/夜猫子的单号逻辑抽为 `checkinOne`/`keepaliveOne`/`blackcatOne`（旅行沿用既有 `travelOne`），手动与定时两路共用，无逻辑复制。
- **智能保活（M7）**：`schedule.keepalive_mode=smart`（默认 `daily` 兼容）时定时保活只刷 `ExpiresAt` 距今 < `smart_keepalive_days`（默认 14 天）的账号——RT 实测恒 60 天滚动（`expiresIn=5184000`），每日全量强刷 ≈97% 是冗余上游调用且构成齐射特征；smart 下 17 号日均刷新量降至 ~0.4 次且各号天然错峰。**手动「全部保活」始终全量**。刷新失败（非 session dead）进退避 30m→2h→6h→24h 封顶，由余额刷新循环驱动重试（修「一轮失败要等 24h」断档）；12153 判死不进退避（死号重试无意义，走连续计数）。
- **配置项**：`schedule` 段新增 `jitter_minutes` / `keepalive_mode` / `smart_keepalive_days` / `probe_dead_hours`；`notify` 段与 `auths.strict_lease` 见上；`config.example.json` 同步；全部热生效（`auths.strict_lease` 除外，进重启清单）。

### 验证

- **单测**：`go test ./... -count=1` 全绿（25 包）。新增 `internal/pool/deadkind_test`（分类契约/状态流转/判定函数 3 例）、`internal/alert/alert_test`（reason 过滤/distinct uid 达标/窗口老化/webhook 载荷与冷却/失败静默/硬上限裁剪 6 例）、`internal/rotaudit/rotaudit_test`（播种后正常轮换/外部检测/Reset 免误报/审计形状（不含明文 RT）/清理过期/指纹稳定性 6 例）、`internal/authlease/authlease_test`（新鲜获取/stale 接管/同机不阻断/异机 strict 拒绝与放行/Release/空目录 6 例）、`internal/scheduler/jitter_test`（偏移稳定性/范围/跨日轮换/17 号分散度/退避序列/退避驱动/smart 过滤/探活复活/探活失败静默 9 例）；既有 refresh 测试随签名适配。
- **沙箱端到端**（`:7871`，生产 17 账号副本、调度全关）：`overview` 透出 `version=1.16.0-panel`、`dead_kind`（6×session_dead + 1×banned）、`mass_kill=null`、`external_rotations=null`；启动日志确认租约获取（`.lease.json` 落盘）、审计播种 17 号、告警配置；`POST /probe_dead_all` 全链路（死号 refresh 回 12153 静默处理）；`GET /panel/api/config` 新字段回显正确。
- **UI 真实点击走查**（chrome-devtools 真实输入事件）：死号「待重登/上游封号」标签渲染；状态筛选 dead=7 行 / ok=10 行；「重登」→ `#reloginVeil` 打开（目标昵称/realm 预选）→「获取授权链接」→ 真实上游授权 URL（`copilot.tencent.com/login?platform=CLI&state=…`）+ 复制/打开按钮；「探测死号」toast「死号探活已开始」；配置页新表单回填（jitter=20 / mode=daily / days=14 / probe 空）；`TestIndexHTMLUniqueIDs` / CSP / `node --check` 断言通过。
- **发布前**：`go build ./...` / `go vet ./...` 干净；版本常量 `1.16.0-panel`。

## [1.15.7-panel] - 2026-10-23

本版为**会话失效治理**：从同源上游 [misakano7545/workbuddy2api-panel](https://github.com/misakano7545/workbuddy2api-panel) 逐补丁移植三项（网关 401 分类 / 余额 401 求证 / RT 单飞），另针对 chat 路径补一处本分支加固（裸 401 不再单发致命）。

**触发背景**（2026-10-23 本机实案）：账号池 6 个账号在 11:41 一次批量刷新后集体 401，面板显示 `upstream client (http 401)` 却是 `ErrClient`（只换号不罚），死号从 11:41 一直挂到 13:40 仍在池内参与调度；查 refresh 端点全部回 `code=12153 invalid_grant: Session doesn't have required client`，确认会话已在上游作废、只能重登。

### 新增

- **网关 401 归类为会话失效**（移植上游）：APISIX/openresty 的 401 HTML 页（`<title>401 Authorization Required</title>`，无 `{"code":…}`/`{"msg":…}` 业务信封）此前落 `ErrClient`——语义是「只换号不罚」，于是死号永远留在池里，每次请求都白打一轮上游、日志刷一串 401。新增 `upstream.IsGatewayUnauthorized(status, body)`，在 `Classify` 的 WAF 403 之后、图片/参数判定之前判为 `ErrSessionDead`。业务层 401（带信封，如 `code=12153`）分类路径不变。
- **余额探测 401 的登录态求证**（移植上游 `internal/scheduler/balance_401.go`）：余额刷新是池内唯一的分钟级健康观测量，此前错误分支只 `log.Printf` + `return`，不碰池状态——上游批量注销会话后面板仍显示「可用」，要等每日 22:00 保活连败满阈（≈3 天）才转 disabled。新增 `noteBalanceAuthFailure`：401 后用 refresh 做权威求证，区分两种成因——refresh **成功**即「降级 token」（billing 恒 401 但 chat 仍可用），换新 token + `ClearSessionDead`，**不误杀**；refresh 回 12153 才计入 `sessionDeadFails`，满 3 次禁用。判定同时看 `Kind == ErrSessionDead` 与 `strings.Contains(msg, "12153")`（上游 12153 文案本地化后可能不含 marker，会落成 ErrClient）。30 分钟退避**只记成功**，避免降级 token 每轮探测都轮换 RT（一天 288 次）。
- **`pool.Status` 透出 `session_dead_fails`**：此前只落 `state.json` 不透出，运维在 `/panel/api/overview` 看不到「离禁用还差几次」的进度。

### 修复

- **并发刷新同一 RT 导致整条 RT 链被上游吊销**（移植上游 PR #7，merge `28497e8`）：同一账号的 refresh token 被两个 goroutine 同时消耗时，第二次会撞上游 rotation/replay 检测（12153 `refresh token is invalid`），把整条 RT 链吊销、账号只能重新 OAuth。旧实现是两段式（锁内读快照 → 锁外 HTTP → 锁内写回），写回守卫只能防重复写，**挡不住第二个刷新请求已经发出**。新增按 `UID + "\n" + RT` 的单飞事务：同 RT 并发共享一个 leader、只打一次上游；按需刷新（`RefreshTokenIfNeeded`）成功后 60s 内复用结果；**keepalive 的强制刷新只共享在途结果、不吃 60s 宽限**（否则上游不换 RT 时会把后续真失败掩盖成成功，破坏 12153 连续计数）；并发落败方双检 token 已换新则返回 nil，不误判 `ErrSessionDead`；leader panic 经 `sync.Once` 释放等待者。
- **落盘重试**：新增 `auth.SaveAtomicRetry`（0 / 100ms / 300ms），chat / keepalive / signin / 余额求证四路统一改走重试。上游已轮换 RT 后落盘抖动一次就会丢新 token，账号下次仍需重登——与 RT 单飞防的是同一类事故（余额取证路径刻意偏离上游 `SaveAtomic`）。
- **chat 路径裸 401 单发永久禁用**（本分支加固，刻意偏离上游一处）：移植上述 401 分类后，一条 chat 请求撞上一次裸 401 即 `Pool.Disable`，而同一事实在余额链路要 3 次 + refresh 求证才判死，口径冲突。若 APISIX 侧短时故障或认证规则误配、对整批 token 统一回裸 401，网关轮转几个号就能在几分钟内清空整池（修复前该形态是 `ErrClient`，只换号不罚，所以这是本补丁新引入的杀伤面）。改为：裸 401 走 `NoteSessionDead` 连续计数，满 `sessionDeadThreshold`（3）次才禁用；**带业务信封的 12153 与 refresh 端点回 12153 仍单发禁用**（权威判据不打折）；`NoteSuccess` 会清计数，网关抖动攒不满 3 次。日志打 `裸 401（session dead 计数 n/3）` 与 `连续 N 次裸 401 — 禁用`，与余额链路口径一致。

### 语义修正

- **`cmd/signin` 的刷新窗口**：`NeedsRefresh(2*3600)` 传的是 7200 **纳秒**（≈ 每次必刷），改为 `2*time.Hour`。属与函数语义对齐的修正，会实质降低 signin 的 RT 轮换频率，**不是等价移植**，单独列出。

### 验证

- **单测**：`go test ./... -count=1` → 21 个包全绿，0 FAIL。新增 `internal/upstream/refresh_test.go`（8 例：单飞 / 强制与按需共享在途 / 宽限复用与过期 / 强制绕宽限 / 落败不误判 / 新鲜跳过 / panic 释放）、`client_test.go` 5 例（401 裸 HTML、空体、纯文本、401+12153、401+未知信封）、`internal/scheduler/balance_401_test.go` 5 例（含本地化 12153 文案）、`internal/server/handler_test.go` 3 例（裸 401 三次才禁 / 信封 12153 一次禁 + 负向日志断言 / 成功清零）。
- **独立 QA 回归（两轮，含真实上游沙箱）**：17 账号副本、`include_disabled_in_tasks=true`、其余任务全关，7871 端口。6 个已失效账号三轮走完 `1/3 → 2/3 → 禁用`，日志从 `upstream client (http 401)` 变为 `upstream session_dead (http 401)`，全量 stdout 过滤旧字符串 **0 命中**；落盘 `disabled=true, reason="12153 session dead"`。健康账号 `6cf0d820` 三轮前后各查一次余额均 **200**、credits 正常、`session_dead_fails` 保持 0，其余 9 个健康号同样未被波及。
- **边界反例**：403+HTML 仍判 `ErrWafBlock` 不进计数；`{"code":10001}` 走 `ErrClient` 不判死；429+12153 混排仍单发禁用；`uerr == nil`（SSE error frame 路径）仍单发禁用；401 后 refresh 回非 12153 错误不计罚；无 RT 账号不 refresh 不计罚。
- **未覆盖**：`-race`（本机无 gcc，并发正确性靠单测 ×10 + 锁序审查 `refreshMu → a.mu` 无反向）；真实「降级 token」账号（池内无样本，用假上游构造）；多进程共享 `auths` 目录（单实例部署不涉及，单飞与退避均为进程内状态）。

## [1.15.6-panel] - 2026-10-22

本版为**上游同步版**：从同源上游 [misakano7545/workbuddy2api-panel](https://github.com/misakano7545/workbuddy2api-panel) 选择性移植 4 项 P0 修复（不合并分支，逐补丁移植，未引入上游的 `/v1/responses`、`/v1/search`、API Key、预算双闸等大功能）。

### 新增

- **`14003` 模型繁忙改用独立短窗口**（移植上游 `f728859`）：上游模型提供方繁忙返回 `14003` 时，此前落到 `status==429` 兜底走 `ErrSoftRate` 的**账号级**阶梯冷却（600s 起、封顶 2h），一个模型的繁忙会连坐整个账号、健康号被无谓停用。本版新增 `pool.CooldownModelBusy`（窗口 `10s` 起、封顶 `1m`，只写 `modelCooldowns[model]`、不碰账号级 `until`；窗口内重复命中不延长、已有更晚冷却不缩短）与 `upstream.IsModelBusy`（`code=14003`，容忍 JSON 空白与字符串形态）。`handler` 侧仅当上游**未给出**恢复时刻（无重置文案 / 无 `Retry-After`）时才走短窗口，给出明确时刻则维持既有口径；`model` 为空时退回账号级路径（避免写 `modelCooldowns[""]` 等于不罚）。**`6004` 的判定与冷却参数逐字节未动**（`IsModelRateLimit` 仍只认 6004）。
- **CST 固定时区**（移植上游 `025cc10`）：新增 `internal/cst`（`Loc`/`Now`/`Day`，固定 UTC+8），收敛此前散落的内联 `FixedZone`，并把**上游自然日语义**的位置统一到 CST：签到日键、次日 04:00 重置、调度 `nextFire` 的 `hours` 解释、连登补签的「昨天」、夜间窗口与促销时段。此前这些点取宿主本地时区，进程一旦跑在非 UTC+8 主机上，日界会整体漂移 8 小时且无任何报错。**`internal/usage`（用时分桶）与 `internal/reqlog`（日志切天）保留宿主本地时区**——那是给操作者看的统计口径，不随本改动变化。

### 修复

- **状态文件写入非原子，掉电会留下全 0/半截文件并冲掉整个账号池**（移植上游 `4356a34`）：新增 `internal/safefile`（`tmp → fsync → rename`；`WriteKeep` 把上一份有效内容保留为 `.bak`，坏文件另存 `.bad-<时间>` 而不污染 `.bak`；`Read` 正文损坏时回退 `.bak` 并打 WARN，两边都坏才报错，文件不存在不复活 `.bak`）。接入 `pool/persist.go`（`state.json`）、`auth/auth.go`（`SaveAtomic`/`LoadDir`，账号文件损坏从「静默跳过」改为 **ERROR 点名**）、`cmd/server/config.go`、`cmd/server/main.go`、`internal/usage`、`upstream/model_catalog.go`。**落盘路径与 JSON 结构一字未改**，只换写法；`auth.LoadDir` 的 glob 仍是 `workbuddy*.json`，`.bak` / `.bad-*` 不会被当成账号加载。
- **出站 `traceparent` 在入站 trace 只有 16 位 hex 时非法**（本版实测发现，上游同源缺陷）：`X-B3-TraceId` 允许 16 或 32 位，而 W3C `traceparent` 的 trace-id **只允许 32 位**。客户端传 16 位 `X-Trace-ID`（Zipkin 式 64 位 trace id）时，旧实现把 16 位原样拼进 `traceparent`，产出官方客户端绝不会发送的非法头——这是比"头族不全"更明显的非官方指纹。修复：16 位入站值**左补零扩展**到 128 位（OpenTelemetry 对 64 位 trace id 的等价做法，链路关系不变），全零（W3C 明令非法）回落恒 32 hex 的 `messageID`；`X-B3-TraceId` 仍保留入站 16 位原值。
- **出站头族与标识对齐官方两版真机**（移植上游 `8f7366f` `d030e0f` `5605781` `edd0dba`）：`headers.go` 补齐 `b3` 单头、`traceparent`、`X-B3-ParentSpanId`、`x-stainless-*` 九项、`x-agent-type`/`x-agent-intent`、`acp-connection-id`（同 `(账号, 会话)` 稳定派生）；`X-Trace-ID` 不再回落 `conversationRequestId`、`SpanId` 独立随机；`X-Product` 恒 `SaaS`（去掉重复的 `X-Product=<name>`）。`cache_key` 从 `wb2a-<uid8>-<hex>`(48) 改为 **UUID v4 形态**(36)，键里不再含 uid 明文与项目缩写（`purpose==""` 时与旧 key 逐字节一致，缓存槽零漂移）。`desktop.go` 的专家对话不再手搓头，统一走 `ChatHeaders`。上报体里的 `wb2api-mp-*` / `wb2api-<ms>` / `wb2api-adopt-*` / `wb2api-night-*` 等自证前缀一律换成 `session.NewConversationID()`/`NewMessageID()`。`conv_fields.go` 给**当前轮最后一条 user 消息**补 `conversationRequestId`/`startsNewUserRequest`/`agent:"cli"`（历史轮次不补、客户端自带值优先、坏 body 原样返回）。`internal/session/ids.go` 的 `NewTraceID`/`NewSpanID`/`NewConversationID` 对齐官方形态。
  - 未采用：上游同批把默认版本抬到 CN 5.8.3 / global 5.8.4 + CLI 2.161.0。版本段是运维可配项（`upstream.client_version` / `cli_version`），需要时在 config 里覆盖，不改代码默认值。
  - 未改动：本地 `sanitize.go` 与 `X-IDE-*` 头族原样保留；`X-Auth-Method`/`X-Userinfo`/`X-Id-Source` 本地本就零注入（上游对应补丁无净改动）。

### 验证

- **单测**：`internal/upstream/headers_test.go` 新增 `TestChatHeadersTraceparentAlways32Hex`（4 子例：32 位原样 / 16 位左补零且保留原值 / 空值现造 / 非法值回落）与 `TestChatHeadersTraceparentRejectsAllZero`；`cache_key_test.go` 断言升级为 UUID v4 形态 + 不含 `wb2a`/`wb2api`/`workbuddy2api` 与 uid 明文；`pool` 新增 14003 短窗口阶梯/不缩短更晚冷却、`safefile` 撕裂文件回退、`cst` 的 UTC 主机回归。全量 `go test ./... -count=1` **18 个包全绿**（基线 16 包 + 新增 `cst`/`safefile` 2 个）。
- **独立 QA 用例**（临时文件，验证后删除）：16 条对抗性用例覆盖「config 缺失仍返回 `fs.ErrNotExist` 让 main 走自动生成」「`.bak`/`.bad-*`/`.tmp` 不被当账号加载」「`TZ=UTC` 下 `cst.Now()` 仍 +8」「连续 3 次 14003 不越过 1m 且账号 `cooling=false`」「`6004` 语义未变」「撕裂文件回退 `.bak`」——其中 **1 条抓到真实缺陷**（即上文 `traceparent`），其余 15 条通过。
- **发布前验证**：本版在沙箱 `:7871`（17 个账号副本、全部调度关闭）对**真实上游**做了端到端验证（healthz 17/17、`/v1/models` 56 个模型、非流式 / 流式 / `/v1/messages` / 工具调用均 200），并于 2026-10-22 15:11 完成生产切换（`1.15.4-panel` → `1.15.6-panel`，停机 5–8 秒）后由真实客户端流量验证；`go build ./...` / `go vet ./...` 干净。

## [1.15.5-panel] - 2026-10-15

### 修复

- **上游免费档排队（`6020 queue.waiting` / `6021 queue.full`）被误判为账号级限流，106 秒内把全池 16/17 个账号烧进冷却（本机实案）**：上游服务端队列积压时返回 `HTTP 429` + 业务码 `6020`（`queue.waiting.title`，带 `queue_position` / `queue_size` / `retry_after`）或 `6021`（`queue.full.title`），响应还带 `client_user_type:"free"`。这是**上游服务端队列水位**，与「哪个账号」「哪个模型」都无关（实测同一时刻换 `cn:kimi-k3-1` 与 `cn:deepseek-v4.1-flash` 回的都是排队码）。`Classify` 此前没有该码，落到 `status==429` 兜底 → 被当成「这个账号被限流了」逐号软冷却。实案时间线：`11:18:46 → 11:20:32` 仅 6 条客户端请求，但每条 `attempts=3`（绕转换号）共 18 次上游调用，**16 个不同账号各吃一次 429、全进 600s/1200s/2400s 阶梯冷却**，面板一片「429 rate limit」，而真凶是上游队列积压。
  - **修复**：新增错误分类 `ErrUpstreamQueue`（`upstream_queue`），判定 `IsUpstreamQueue`（非 2xx + 业务码 6020/6021，或 `queue.waiting.title` / `queue.full.title` 文案兜底；码位容忍 JSON 空白与字符串形态）。`applyErrorPolicy` 对该类**零动作**——不冷却、不熔断、不 `NoteError`、不喂连败（把队列积压记成账号限流正是全池被烧穿的根因）。
  - **新增进程级排队门控 `queueGate`（`internal/server/queuegate.go`）**：与 WAF IP 级门控（`wafip.go`）同哲学但**不靠多号取证**——排队码单条响应就已自证是队列水位，故首次命中即激活 fail-fast：命中处（`chatCompletions` 轮转循环内）立即终止轮转，且门控激活期内后续请求**不发上游请求**直接回 429（队列堵着时发出请求只是把一个请求放大 `MaxRotate` 倍再喂给已过载的上游、并把健康号白白推进冷却）。门控时长采信上游 `retry_after`（缺失回落 `estimated_wait`，再回落 60s），钳到 `[15s, 2m]`；**任一请求成功即清除**（上游队列疏通后不被网关自己挡住）。进程内状态、重启清零。
  - **末端错误映射独立化**：排队回 `429` + 独立 `code=upstream_queue_busy`（此前会与账号限流共用 `rate_limit_exceeded`），`message` 透传上游排队原文（含 `queue_position` / `retry_after`），`gateway_hint` 明说「not an account problem; switching accounts or models will not help」——避免用户/客户端把队列积压读成账号问题而做无谓的换号/换模型。
  - **面板与 `/status` 可辨**：`/panel/api/overview` 与 `/status` 新增 `upstream_queue` 字段（激活时给 `until` / `code` / `position` / `size` / `retry_after`，未激活为 `null`），面板账号池上方新增「上游队列忙」横幅，明确写出「与账号无关、换号换模型都不绕过、已暂停轮转、无需手动解冻」——把队列积压与账号限流在界面上彻底分开（2026-10-15 的认知根源就是界面上只显示「429 rate limit」）。

### 验证

- **单测**：`internal/upstream/client_test.go` 的 `TestClassify` 新增 9 条排队断言（6021 / 6020 本机实测原文、码位字符串与空白形态、嵌套 `error.data`、文案兜底、`200+排队码` 不误判、`6004` 不被劫持）；新增 `TestParseQueueInfo`（6020 完整 data / 6021 无 data / 数字字符串 / 非排队与非 JSON）与 `TestIsUpstreamQueue`（10 例，含 `200` 与普通 `429` 反例）。`internal/server/handler_test.go` 新增端到端用例 `TestChatUpstreamQueueFailsFastWithoutPenalty`（三账号池断言**只打一次上游**、回 `429 upstream_queue_busy`、透传上游排队原文、**0 处冷却/禁用/熔断/errTotal**）、`TestChatUpstreamQueueGateBlocksRotationWhileActive`（第二次请求**零上游调用**且响应带 `queue_position`）、`TestChatUpstreamQueueGateClearsOnSuccess`、`TestQueueGateActivationAndDuration`（5 子例：时长采信与上下限钳制、`clear` 归零）。
  - **负向验证**：临时移除 `Classify` 的排队分支 → `TestClassify` 报 `=soft_rate want upstream_queue`（复现全池误冷却的原始分类）；临时移除轮转处的 `noteQueue` → handler 用例复现**请求放大**（`calls=map[at-a1:1 at-a2:1 at-a3:1] want exactly 1`）与门控未激活，证明测试能抓到回归。两处均已恢复。
- **真实二进制端到端**（沙箱 `:7873`，global 账号指向本地假上游）：假上游回 `429 {"code":6021,"msg":"queue.full.title"}` → 网关回 **`429 upstream_queue_busy`**，`message` 原样带 `6021/queue.full.title/requestId`，**上游只被调用 1 次**；门控激活后第二条请求**零上游调用**直接回 429 且 `message` 带 `queue_position=5399`；`/status` 与 `/panel/api/overview` 均透出 `upstream_queue`，账号 `cooling=false`（零惩罚）；切假上游为成功模式、门控过期后请求回 **200** 且 `upstream_queue` 自动归 `null`。
- `go build ./...`（Go 1.27.0）、`go vet ./internal/upstream/ ./internal/server/ ./internal/panel/ ./cmd/server/` 干净，`go test ./... -count=1` **18 包全绿**。

## [1.15.4-panel] - 2026-10-14

### 修复

- **上游 `11133 model_param_invalid` 被误判为「只换号不罚」的未知 4xx，导致请求长时间无响应（本机 ZCode + `cn:kimi-k3-1` 实案）**：上游模型提供方拒绝请求参数时返回 `HTTP 400` + 业务码 `11133`（`Invalid request parameters` / `extError.code=400001`，义为「参数不满足该模型要求」，如模型不支持某能力）。`Classify` 此前**没有 11133 分支**，它落进通用 4xx 兜底的 `ErrClient`——按设计 `ErrClient` 只换号不罚、但**继续轮转**并喂连败计数。于是同一个 body 被网关连续换 3 个账号重试，三号全撞同样的 11133（`payload.go` 早已记录「schema 级拒绝换账号无用」），轮转烧满后末端落到「其余保持 503」；客户端（ZCode）判定 503 可重试，按指数退避最多重试 11 次（单次退避涨到约 28s），表现为**会话长时间无响应、长时间转圈**。
  - **修复**：新增错误分类 `ErrModelParamInvalid`（`model_param_invalid`），与既有的 `ErrBadParams`（11101）/ `ErrImageInvalid`（11135）/ `ErrPromptTooLong`（11115）同属**请求级错误**——`chatCompletions` 命中即**立即透传上游原文回 400、终止轮转**（不换号、不罚号、不喂熔断/连败），客户端得到确定的 400 而非可重试的 503，不再陷入长退避重试。
  - 分类判定：`HTTP 400` + `isModelParamInvalid(body)`（复用 hint 层既有形态判定：`code 11133` / `extError.code=model_param_invalid` / 精确文案），并绑定 400 状态码收紧（`500` 等非请求级状态码不误归）。
  - `applyErrorPolicy` 增补 `ErrModelParamInvalid` 分支（零动作，同 `ErrPromptTooLong`/`ErrImageInvalid` 待遇，仅为文档完备）；`/v1/messages`（Anthropic 路径）复用同一 `chatCompletions` 管线，同步受益。

### 验证

- **单测**：`TestClassify` 新增 11133 断言——`{"code": 11133, ...model does not support image}`、真实错误体（`extError.code=400001`）、`{"code": 11133, "msg":"x"}` 均归 `ErrModelParamInvalid`；`{"code":11133}` + `500` 状态码归 `ErrServer`（防过宽）。`internal/server/handler_test.go` 新增端到端用例 `TestChatModelParamInvalidFailsFastWithoutPenalty`：两账号池断言**只打一次上游**（`bad` 1 次、`good` 0 次，**零轮转**）、直接回 400、账号完好（无冷却/禁用/熔断/errTotal）。
  - **负向验证**：临时把 11133 改回 `ErrClient`，两条用例如期失败——`Classify` 断言报 `=client want model_param_invalid`，handler 用例复现原始故障形态 `code=503 body={"error":{"code":"no_healthy_account",...}}`，证明测试能抓到回归。
- **真实二进制端到端**（本机沙箱 `:7869` + 指向本地假上游的 `global` 账号，全部调度与备份禁用）：上游返回 11133 → 网关回 **HTTP 400 `model_param_invalid`**（`/v1/chat/completions` 与 `/v1/messages` 两条路径均验证），请求日志显示**仅一次上游调用**（零轮转）。
- **多分类不串味验证**（同一沙箱，按模型分派不同上游错误）：`11133→model_param_invalid/400`、`11101→bad_params/400`、`11135→image_invalid/400`、`11102→model_unavailable/400`、内容拦截`→content_blocked/400`、限流`→rate_limit_exceeded/429`、`5xx`/通用 4xx 保持原语义（单账号池无号可轮时仍 503），各分类互不影响。
- `go build ./...`（Go 1.27.0）、`go vet ./internal/upstream/ ./internal/server/` 干净，`go test ./... -count=1` 18 包全绿。

## [1.15.3-panel] - 2026-10-14

### 修复

- **用量时序图的悬停提示看不出含义（面板答疑发现）**：提示文案沿用了 OpenAI API 术语与原始 ISO 串，中文界面里靠猜——原文案 `2026-10-14T00  11.00M prompt / 22.9k completion / 47 次`，既没说清「`T00` 是哪一段」（是 00:00 这一小时还是当天？），也没给出用户最直观看到的柱高（总量），还得自己做加法。改为三段式中文明示：**时间段 · 输入 + 输出 = 合计 · N 次**，例如 `10-14 00:00–01:00 · 输入 11.00M + 输出 22.9k = 合计 11.02M · 47 次`。时间段按桶粒度展开（小时桶 `MM-DD HH:00–HH+1:00`，日桶 `MM-DD 全天`；23 点收尾写 `24:00`，避免回绕成次日 00:00 产生歧义）。
- **柱子悬停时提示偶发不弹出**：网格线 / 均值线 / 基线 / 轴刻度与标注文字都是几何叠加在柱子上的 SVG 元素，默认 `pointer-events: auto` 会截断柱子的命中测试——跨天日期分隔线恰好压在柱子中心时，悬停落在线上、柱子的 `<title>` 不弹（柱子越窄越明显）。修复：`.uschart-body line, .uschart-body text { pointer-events: none; }`，让装饰元素不参与命中测试。
- **术语统一**：用量区的用户可见标签从 API 术语改为中文——图表图例 `prompt / completion` → `输入 / 输出`，用量明细表头 `Prompt / Completion` → `输入 / 输出`，指标卡 `prompt / completion` → `输入 token / 输出 token`，占比条 tooltip 同步。JSON 字段名（`prompt_tokens` 等）保持不变。

### 验证

- **单测**：`TestAppJSUsageChartBarClass` 的 tooltip 断言从「含原始 ISO 串」升级为「**逐点精确比对完整文案**」，并新增 `noLegacyTerms`（tooltip 内不得再出现 `prompt` / `completion`）；新增 `TestIndexHTMLChartPointerEvents` 断言装饰元素的 `pointer-events: none` 与 `rect.usbar:hover` 仍在。两条断言均做**负向验证**——把术语改回 `prompt` 后前者失败（`noLegacyTerms:false`、`titlesPerPoint:false`），符合预期。
- **真实浏览器走查**（本地沙箱 `:7867`，载入生产用量数据副本）：真实鼠标点击导航进入「用量」→ 24 根柱逐根 `elementFromPoint` + 祖先链归属断言**全部命中自身 `<g>`（0 处错配）**；修复前被跨天分隔线截断的那根柱子现已正常。截图那条对应的桶读出 `10-14 00:00–01:00 · 输入 11.00M + 输出 22.9k = 合计 11.02M · 47 次`，与截图数字一致。
- `go build ./...`、`go vet ./internal/panel/` 干净，`go test ./... -count=1` 全绿。

## [1.15.2-panel] - 2026-10-13

### 修复

- **Anthropic 兼容层拒绝「对话中途 system」，ZCode 接入直接 400**（本机接入实测发现）：客户端会把中途注入的系统提醒作为 `{"role":"system"}` 放进 `messages` 数组（Anthropic Messages API 的 mid-conversation system 形态，ZCode、Claude Code 均会发），而适配层的 role 白名单只放行 `user` / `assistant`，命中即回 `400 messages[n]: unsupported role "system"`——在 ZCode 侧表现为「Provider rejected the model request / invalid_request status=400」。修复：`convertAnthropicMessage` 增加 `system` 分支，透传为 OpenAI `role:"system"` 消息并保持其在消息流中的既有位置（既不合并、也不重排）；`content` 为字符串或文本块数组都归一为纯文本，空 content 直接丢弃（不向上游转发空 system 消息）。
- 白名单外的 role（`developer` 等）仍照旧拒绝，保持「畸形请求不静默透传」的既有约束。

### 验证

- **单测**：新增 4 条——中途 system（字符串形态 / 文本块数组形态）透传且位置不变、空 content 的中途 system 被丢弃、白名单外 role 仍报错；`go test ./internal/server/ -run Anthropic -v` 共 20 条 Anthropic 用例全过。
- **端到端复现与上游语义核对**（本机 `:7863` 生产实例）：修复前 `/v1/messages` 带中途 system 返回 `400 unsupported role "system"`；上游侧经 `/v1/chat/completions` 实测接受 messages 中段的 system（单条中途 system、以及「顶层 system + 中途 system + user」组合）均 `200`，故透传方案与上游语义一致（此前 `internal/upstream/payload.go` 注释中「上游对多 system 的行为尚未实测」的空白本次补齐）。
- `go build ./...` 干净，`go test ./... -count=1` 16 包全绿。

## [1.15.1-panel] - 2026-10-13

### 修复

- **用量时序图的悬停提示绑错元素（面板实测发现）**：`<title>` 被写成 `<svg>` 的**直接子元素**，而 SVG 里 `<title>` 只描述它的**父元素**——浏览器于是把它当成整张图的说明、且只取第一个，导致**不论悬停哪根柱子，提示都显示第一个时间桶的数字**（实测：在 14:00 的 23.97M 峰值柱上悬停，显示的是 09:00 的 4.62M / 44.6k / 65 次）。修复：每个点的「prompt 柱 + completion 柱 + `<title>`」用 `<g>` 包住，提示回到各自的柱子。
- 顺带把该行为固化成断言：`internal/panel/frontend_test.go` 的图表用例新增三项——`<svg>` 的直接子元素里不得出现 `<title>`（修复前为 2）、每个数据点一个 `<g>`、每个 `<g>` 恰好一个 `<title>` 且对应各自的时间桶。

### 验证

- 新增断言在修复前会失败（`<svg>` 直接子 `<title>` 计数 2 / 归属错位），修复后通过；`go build ./...`、`go vet ./internal/panel/` 干净，`go test ./... -count=1` 16 包全绿。
- **真实浏览器走查**（本地面板 + 把生产用量数据复制进沙箱以复现原图）：先逐柱用 `elementFromPoint` + 祖先链断言归属（`<svg>` 直接子 `<title>` = 0，5 个点各自命中自己的提示）；再用**真实鼠标移动** + `mouseover` 监听复核三根柱子——09:00 → `4.62M prompt / 44.6k completion / 65 次`、14:00 → `23.97M / 313.7k / 149`、15:00 → `24.82M / 249.7k / 193`，各自命中互不串台。
- 说明：原生 `<title>` 提示由浏览器 UI 层绘制、**不出现在页面截图里**，因此验收以「真实鼠标事件实际命中的归属」为准（截图仅作图表渲染留档）。

## [1.15.0-panel] - 2026-10-13

### 新增

- **Anthropic Messages API 兼容层 `POST /v1/messages`（含 `POST /v1/messages/count_tokens`）**：Anthropic 协议客户端（Claude Code、ZCode 等）可直接把 base URL 指向本网关。实现策略是**适配而非另起一套**：Anthropic 请求 → 内部 OpenAI chat body → 复用既有 `chatCompletions` 管线（挑号 / 轮转 / 超时与 WAF 处置 / 记账）→ 响应翻译回 Anthropic 形状（流式用「转换型 ResponseWriter」把 OpenAI SSE 逐帧改写为 `message_start` / `content_block_start` / `content_block_delta` / `content_block_stop` / `message_delta` / `message_stop` 事件序列；非流式聚合为 message 对象）。错误统一为 Anthropic 错误体（`{"type":"error","error":{"type":…,"message":…}}`，状态码映射 `authentication_error` / `invalid_request_error` / `rate_limit_error` 等）。请求侧支持 `system`（字符串或文本块数组）、文本 / 图片 / `tool_use` / `tool_result` 块、`tool_choice`、`stop_sequences`；非 `web_search` 的其它服务端工具（`web_fetch_*` / `code_execution_*`）出站前静默剥离，模型照常作答（能力降级而非报错）。
- **服务端 `web_search` 工具由网关自执行**：上游供应商不实现任何服务端工具，故客户端声明 `web_search_*` 时由网关注入函数工具 → 模型决定查询 → 网关执行检索（`internal/websearch`：so.com 结果页抓取与解析，`data-mdurl` 取真实 URL、`res-title` / `res-desc` / `data-result-summary` 取标题与摘要、`page_age` 规范化）→ 以 `server_tool_use` / `web_search_tool_result` 块回吐客户端，同时把结果以 `role:"tool"` 回灌模型继续作答。一轮内支持多轮检索（`max_uses` 预算，缺省 8、钳制 1..8）；预算耗尽自动**撤掉搜索工具 + 追加显式限额提示**；正文完全没引用来源时自动补 `Sources:` 链接列表（客户端 WebSearch 工具从正文 Markdown 链接提取来源）；检索失败以 `web_search_tool_result_error` 回执、不阻断整轮作答；模型单轮同时调用客户端工具时，检索照常执行但立即终局，把客户端工具以 `tool_use` 交回（网关内部搜索循环与客户端工具循环不混跑）。
- **双凭证鉴权**：`internal/httpauth.VerifyAny`——Anthropic 端点同时接受 `x-api-key: <api_key>` 与 `Authorization: Bearer <api_key>`（任一命中即通过，仍走 SHA-256 摘要 + 常量时间比较）。
- **伪工具调用文本清洗（`internal/server/dsml.go`）**：模型对「想调用但不可用的工具」会把调用语法当**正文**吐出，实测两种形态——全角竖线 DSML 标记（开块 / 参数 / 闭块，`calls` / `invoke` / `parameter` 标签）与 `<tool_call>{…}</tool_call>` 伪 XML 调用（同一提示词约 1/3 次数出现）；两者在**流式与非流式路径一致清洗**（流式为增量过滤：跨帧 holdback、字节级锚点、64KB 兜底），`<tool_call>` 形态只在块内是「工具调用形状的 JSON」时丢弃——正文里对语法的引用、普通 JSON 原样保留，防误伤。

### 修复

- **`StripDSMLText` 过度截断**：完整块剥离后，残留的闭合标签会再次触发「截到文末」规则，把块之后的正常正文整段吞掉（单测复现：`正文开头` + 块 + `正文结尾` → 只剩 `正文开头`）。未闭合尾规则改为只认**起始**（非闭合）标记。
- **流式过滤器漏判闭合形态的标记起点**：只认「尖括号紧跟双竖线」，闭合标签的斜杠挡在前面，导致残留的闭合标签被当正文放行——端到端实测该缺陷会把一个闭合 `calls` 标签（17 字符）作为整段正文下发给客户端。锚点改为「尖括号 + 可选空白 + 可选斜杠 + 空白 + 双竖线」。
- **逐字节 / 逐片喂入时的 holdback 缺口**：半截多字节竖线、半个锚点会被当正文放行（且 `strings.ToLower` 对半个多字节字符的替换会让长度与索引错位），改为字节级锚点 + 只折叠 ASCII 的 `asciiLower`，补齐前缀扣留判定。
- **`<tool_call>` 形态清洗漏写标签之前的前缀**：删除伪调用块时把块之前的正常正文一并丢掉（新增单测锁定）。
- **挂起态收尾判定**：流在 `<tool_call>` 未闭合时结束，改为按**载荷**（开标签之后）而非整段缓冲判断是否伪调用；非伪调用载荷会重新扫描残余锚点后原样放行。

### 变更

- `config.json` 新增 `search` 段：`enabled`（缺省 `true`）、`max_results`（缺省 5，钳制 1..10）、`timeout_seconds`（缺省 10，钳制 1..60），越界静默钳制；`config.example.json` 同步补充。
- 面板「账号池」批量按钮（全部签到 / 旅行巡检 / 活跃上报 / 全部保活）补充悬浮说明（`title`）：把各按钮实际触发的动作、与每日定时任务的对应关系写在按钮上，降低「点了会发生什么」的猜测成本。
- 版本号 `1.14.2-panel` → `1.15.0-panel`（`cmd/server/main.go` 的 `appVersion`）。

### 验证

- **单元测试**：`internal/server/anthropic_test.go` 21 用例（请求映射 / 图片与未知块 / 服务端工具剥离 / 非流式与流式翻译 / 工具调用事件 / 鉴权 / 参数校验 / `count_tokens` / 检索编排的多轮、预算耗尽与后端失败 / 错误体形状 / DSML 两种形态的整段与流式清洗 / 真实帧切分 / 截断兜底）；`internal/httpauth` 新增 `VerifyAny` 11 子用例；`internal/websearch` 5 用例（richsum、多空格开标签、畸形条目、去重截断、空查询与拦截页）。`go build ./...`、`go vet`（server / httpauth / websearch / cmd/server）干净，`go test ./... -count=1` **16 包全绿**。
- **端到端**（独立沙箱实例 `:7866`，隔离 `auths/`，全调度与备份禁用，真实上游账号 + 真实 so.com 检索）：① 非流式多轮检索 3 次——`richsum` 解析出 title / url / page_age、`encrypted_content` 已填、`usage.server_tool_use.web_search_requests=3`、正文 1819 字含来源链接；② 流式事件序列完整（`message_start` → `message_stop`、5 个内容块）且正文 1700 字含来源；③ `max_uses=1` 预算耗尽——实际检索 1 次、无 DSML 泄漏、模型基于已有结果作答；④ 客户端自定义工具回传——`stop_reason=tool_use` 且 `tool_use` 块为客户端工具；⑤ 鉴权失败 401 / 缺参 400 均为 Anthropic 错误体，`count_tokens` 200；⑥ 伪调用泄漏路径 6 次采样（「模型想搜但未声明工具」场景）：**零残留**，其中 5 次伪调用被整段清除（正文为空，属预期：该轮模型只吐了伪调用）、1 次正文 1106 字完整未被误伤。

## [1.14.2-panel] - 2026-10-12

### 新增

- **导入格式兼容升级：嵌套形账号文件 / 扁平单对象 / zip 整包 / 多文件**。`POST /panel/api/import/cockpit` 从「仅 cockpit 扁平数组」升级为逐文件、逐元素的形状嗅探（复用 `auth.Parse` 的 probe 双形态解析模式），直接吃下四类既有产物，前端「导入 JSON」不再对合法账号文件报错：
  - **嵌套形**（`{"account":{...},"auth":{...}}`，本面板 `auths/` 落盘 / 插件输出口径，秒级 `expiresAt`）单对象或数组——此前单对象直接 400（`cannot unmarshal object into []panel.cockpitAccount`）、嵌套数组全员 skipped（`missing required fields`），是导入受阻的主要来源；
  - **扁平单对象**与**嵌套形 + cockpit 扁平条目的混合数组**（逐元素嗅探，`realm` 显式优先、`expiresAt` 秒↔毫秒自动对齐）；
  - **zip 整包上传**：自动解包内部 `*.json`（跳过目录条目 / `__MACOSX` / `._` 前缀 / 非 json 文件；条目 4MB 读取上限防 zip bomb），包内单个坏文件只记 `errors` 不阻断其余；
  - **多文件 multipart**（前端 input 加 `multiple`，一次可选多个 json / zip）。
- 前端：「导入 JSON」页签提示文案与 `accept` 更新（`.json,.zip` + `multiple`）；导入结果区 `#importErr` 展示 `errors` 前 3 条明细（此前仅写入 console）。

### 变更

- 导入错误语义分层：整个请求只有一个负载单元时硬错误直接 400（保留既有单文件行为与文案）；多负载（zip / 多文件）时单个负载失败降级为 `errors` 条目。`total` 口径 = 所有负载单元中提取到的账号条目数（含无法解析条目）。
- 无法识别的形状报错更明确（`unrecognized format: no account fields`，此前笼统 `invalid json`），并带来源文件名前缀（如 `weird.json: unrecognized format: ...`）。
- cockpit 扁平数组口径与导出口径零改动（往返契约不动，既有测试全绿为回归门禁）。

### 验证

- 新增 `roundtrip_test.go` 六用例：嵌套单对象、嵌套数组混合 cockpit 条目、数组坏元素跳过、扁平单对象、zip 整包（2 好 + 1 坏 + 无关文件）、无法识别形状 400；既有三用例（导出导入往返 / 旧格式回落 / 零过期兜底）回归全绿。`go vet` 干净，`go test ./... -count=1` 全绿（15 包）。
- 真实浏览器走查（临时实例，隔离端口 `:7864` 与独立 auths 目录）：添加账号 → 导入页签 → 上传 zip（3 个嵌套形账号 + 1 坏 json + 1 无关文件）→ 「导入完成：成功 3 个」+ 坏文件明细红字（断言祖先链含 `#addTabImport`）→ 账号列表渲染 3 个新账号；非法 JSON 单文件 → 「导入失败：weird.json: unrecognized format」（清晰指向来源与原因）；账号落盘嵌套形无损（token / realm / 秒级时间戳原值）。
- 走查环境说明：本次走查在本机 ZCode 内置浏览器（IAB）执行，该后端定位器/坐标点击在本页面持续超时（宿主工具限制），点击动作经页面内真实 handler 触发完成；其余链路（change 事件 → fetch 上传 → 后端解析 → DOM 渲染）均为真实执行，断言按规范验证祖先链。

## [1.14.1-panel] - 2026-10-11

### 修复

- **导出 → 导入往返不完整（真实服务端到端实测发现）**：用边界账号（带 device_token / 显式 realm 与 domain 推断不一致 / 零过期时间戳）实测「面板导出 → 面板导入」全字段对比，发现三处缺口并修复两处：
  - **device_token 丢失**：导出/导入格式均无 `device_token` 键，带设备风控 Token（X-Device-Token 头来源）的账号往返后该头静默消失。修复：`cockpitExportAccount` / `cockpitAccount` 补 `device_token`（omitempty / 空不落盘），导入写回 auth 文件。新增 `auth.DeviceTokenValue()` 带锁访问器（出站取值点 `upstream/client.go` 既有直读保持不变——该字段落盘后静态）。
  - **显式 realm 被搬家**：导出格式无 `realm` 键，导入按 domain 推断——显式 `realm=global` 但 domain 为空/CN 域的账号（手工标注场景）往返后变成 cn，路由被切到错误域。修复：导出补 `realm`（`RealmStored()`，omitempty）；导入**显式标识优先**（`ResolveRealm(acc.Realm, acc.Domain)`），无显式标识时回落 domain 推断（cockpit-tools 导出等旧格式行为不变，测试锁定）。
  - **零过期时间戳回落 +365d**（未改，既有兜底设计）：`expires_at=0` 的账号导出时 omitempty 省略、导入回落 +365 天——正常账号均有过期时间（keepalive 持续续期），影响面为零，测试锁定该语义防漂移。
  - 导入的上游副作用（注册激活 / trial / 签到 / 余额刷新）增加 `Upstream == nil` 守卫：裸装配（测试面板）导入不再 panic，导入核心语义（凭据落盘 + 入池）不依赖上游。
- 兼容性：导出 JSON 新增 `realm` / `device_token` 键对 cockpit-tools 无影响（serde 默认忽略未知字段，已核对其 `WorkbuddyAccount` 无 `deny_unknown_fields`）；旧格式（无这两个键）导入行为不变。

### 验证

- 新增 `roundtrip_test.go`：导出 → 导入全字段往返（token/昵称/过期秒↔毫秒/domain/tags/realm/device_token）、旧格式回落推断、零过期兜底三个用例。
- 真实服务端到端复测（修复版）：4 个边界账号导出 → 导入全字段对比 **全部完美往返**（含 device_token 保留、显式 realm 保留）。
- `go vet` 干净；`go test ./... -count=1` 全绿（15 包）。

## [1.14.0-panel] - 2026-10-11

### 新增

- **账号回收站（软删除）**：面板「移除账号」不再硬删凭证文件，改为移入 `data/trash/`（Docker 持久化卷内），可在回收站弹窗**恢复**（移回 `auths/` 并热加载进池）或**彻底删除**（二次确认）；超期自动清理（`trash.retention_days`，默认 30 天，`0` = 永久保留）。删除时刻记于文件 mtime，不引入额外元数据文件；同 uid 重复删除自动加时间戳共存；跨盘移动回退 copy+delete。未注入回收站目录的旧装配保持既有硬删行为（零回归）。
- **账号标签（tags）**：账号可打多个标签（面板「标签」弹窗，逗号分隔，归一化 trim/去重/限量 16×32 字符），落盘 auth 文件 `account.tags`（旧文件兼容），账号行徽章展示 + 列表按标签/关键字筛选；cockpit 导出/导入格式对齐 cockpit-tools 的 `tags` 字段（`Option<Vec<String>>`），双向迁移不丢分组信息。
- **余额预警（面板内横幅）**：账号积分低于「积分保底线」（`pool.credit_floor`）时，账号池页顶部横幅列出触底账号与剩余分值——与选号侧保底共用同一阈值，零新增配置、零上游请求（overview 现算缓存值）；积分与总额均为 0（从未查询）的账号不误报。
- **定时备份**：每日整点（`backup.hour`，默认凌晨 3 点）把 `auths/*.json` + `state.json` 打包为 zip 落 `data/backups/`（**不含 config.json**，避免 api_key 明文扩散），保留 `backup.keep` 份（默认 7）轮转；文件名毫秒精度 + 冲突自动外推重命名（手动连点 / CI 高速循环不会同名覆盖，且文件名字典序恒等于时间序）。回收站弹窗内提供「立即备份 / 备份列表 / 下载」（Content-Disposition 附件，便于把备份拿出容器；列表按完整 mtime 新→旧排序）。

### 变更

- **配置**：`config.example.json` 与配置页新增 `trash.retention_days`、`backup.enabled` / `backup.hour` / `backup.keep` 四项，均热生效（`panel.SetTrashRetention` / `SetBackupSettings`）；旧配置缺键走默认值，无感升级。
- **overview 接口**：`GET /panel/api/overview` 新增 `tags`（uid→标签）、`credit_floor`、`low_credit`（触底账号列表）三个纯增量字段。
- **新增 API**：`GET /panel/api/trash`、`POST /panel/api/trash/{name}/restore|purge`、`POST /panel/api/trash/purge_all`、`POST /panel/api/backup/run`、`GET /panel/api/backup/list`、`GET /panel/api/backup/{name}/download`、`POST /panel/api/accounts/{uid}/tags`。回收站/备份文件名均做白名单校验（`workbuddy-*.json` / `wb2api-backup-*.zip`，纯文件名，防路径穿越）。

### 验证

- `go test ./... -count=1` 全绿；新增 `internal/auth/tags_test.go`（归一化 / 落盘往返 / 旧文件兼容 / 变更检测）与 `internal/panel/trash_backup_test.go`（软删→恢复→彻底删全链路、同名冲突共存、过期清理、保留期热改、备份 zip 条目 / keep 轮转 / 下载与穿越拒绝、overview 预警与标签透出、旧装配回退硬删与 501）；`TestIndexHTMLUniqueIDs`（id 全局唯一门禁）与 `TestAppJSSyntax`（node --check）通过。
- 真实浏览器点击走查（chrome-devtools，真实账号数据）：预警横幅渲染与出池联动、标签编辑→徽章→双维筛选、移除（新确认文案）→回收站恢复（标签随文件往返）→彻底删除、手动备份→列表出现→下载按钮、配置页四项回填与保存持久化，全部通过。

## [1.13.4-panel] - 2026-10-11

### 修复

- **导出弹窗列表不可见（用户实测阻断级）——`id="expList"` 与既有元素重名**：面板账号页原本就有隐藏的 `#expBox` 盒子，内含 `#expList`（`index.html:669`）。导出弹窗（1.13.1 起）也用了 `id="expList"`，而 `getElementById` 恒取文档顺序第一个——于是弹窗的账号行被渲染进了**页面主区域那个旧容器**（被弹窗遮罩盖住）：用户看到空列表、点击无效，但计数/全选等所有逻辑"正常"（4/4），且所有基于 `getElementById` 的自动化断言全部假阳性。修复：弹窗内 `#expList` 改名 `#expAccList`（`index.html` + `app.js` 5 处引用），与既有元素彻底解耦。
- **回归防御**：`frontend_test.go` 新增 `TestIndexHTMLUniqueIDs`——解析 index.html 全部 `id="…"` 断言唯一，把"id 冲突导致 JS 静默写错容器"这类事故前移到 CI（本次事故的正确性教训：DOM 层级断言必须验证祖先链，仅凭 getElementById 内容断言会假阳性）。

### 排查记录

- 1.13.2 的缓存修复与 1.13.3 的 DOM API 渲染加固方向正确但未触及本根因；真网关 + 真数据 + 真实鼠标点击复现后，经 `elementsFromPoint` / 祖先链检查定位（点击被遮罩拦截、列表祖先链不含弹窗）。
- 真网关全流程实操验证（4 账号、真实点击）：弹窗内列表渲染（祖先链含 `#exportVeil`）、单选/双选计数联动（已选 2/4）、导出请求 `?uids=<2 个选中 uid> → 200` 浏览器下载触发。

## [1.13.3-panel] - 2026-10-11

### 修复

- **导出弹窗改用 DOM API 逐元素创建 + 关键样式内联**（终极兼容方案）：用户环境曾稳定复现"4 个账号已进 DOM（计数 4/4）但整行不可见"的渲染错乱，而同一份代码与数据在标准 Chrome 实例上完全正常——判定为浏览器环境（插件 / 扩展改写 DOM 或缓存层）与 `innerHTML` 字符串拼接的兼容性问题。改为：
  - `createElement` + `textContent` 逐元素构建账号行（账号昵称 / uid 不再经 HTML 字符串，顺带消除注入面）；
  - `display:flex` / 复选框尺寸 / 间距等**关键样式以内联 style 写入**，任何全局 CSS、浏览器插件、样式改写都无法覆盖（CSP 已允许内联样式）；
  - 行保留 `min-height:14px` 兜底，状态徽标为固定枚举 innerHTML。

### 验证

- `go test ./internal/panel/` 全绿（app.js 语法校验 / CSP 断言）。
- 4 账号实例浏览器实测：列表 139px、行内样式生效（computed style `display:flex`、行高 34px）、默认全选 4/4、单选取消 → 3/4、导出请求 `?uids=…→ 200`、console 无 JS 错误。

## [1.13.2-panel] - 2026-10-11

### 修复

- **面板静态资源增加 `Cache-Control: no-cache`**（`index.html` 与 `app.js` 响应）：此前无任何缓存头，浏览器会启发式强缓存 app.js；html 与 js 是同版本强耦合的两份独立文件（弹窗 DOM 与交互逻辑分属两处），升级网关后浏览器可能继续用旧脚本拼新页面，出现半新半旧的错乱界面（如导出弹窗列表空白）。改为 no-cache 协商校验后，网关更新前端即生效，无需用户强刷。
- **导出弹窗健壮性加固**（`app.js` `openExport`）：账号列表渲染全程 try/catch，任何异常都会在列表区显示明确错误文案（不再退化为空白条）；`uid` / `nickname` 全部防空（`String(... || '')`）；渲染失败时"导出选中"按钮保持禁用。
- **弹窗样式兜底**：加载/错误态固定最小高度与居中文案（`.exp-loading`），空列表不再是一条细线；复选框显式尺寸（`.exp-check` 14px + accent-color），防全局样式干扰；列表容器 `min-height` 兜底。

### 验证

- `go test ./internal/panel/` 全绿（app.js 语法校验 / CSP 断言 / 鉴权 / 回环）。
- 4 账号独立实例浏览器实测（禁缓存重载）：列表 4 行渲染、行高与复选框尺寸正常（computed style 断言）、单选导出请求 `?uids=…`（3 个 uid）→ 200、console 无 JS 错误（仅 favicon 404，无害）、响应头含 `Cache-Control: no-cache`。

## [1.13.1-panel] - 2026-10-11

### 新增

- **导出弹窗：账号勾选（单选 / 多选 / 全选）**
  - 面板顶部「导出」按钮由"直接全量导出"改为打开**导出选择弹窗**（`index.html` 新增 `exportVeil`，`app.js` 新增 `openExport` / `expSync` / `expSetAll` 交互）。
  - 弹窗内按账号逐行列出昵称、uid、积分与运行状态（可用 / 冷却中 / 已暂停 / 已禁用），复选框勾选，默认全选。
  - 头部「全选 / 全不选」开关与行勾选双向联动，实时显示「已选 N / M」计数。
  - 「导出选中」按钮：全选时走全量导出（不带 `uids` 参数），部分选中时按选中 uid 拼接 `?uids=` 过滤导出；成功后自动关闭弹窗并 toast 提示导出条数。
  - 后端无需改动：复用 1.13.0 的 `GET /panel/api/export/cockpit?uids=` 过滤语义。

### 验证

- `go test ./internal/panel/` 全绿（含 app.js 语法校验、CSP 断言）。
- 独立测试实例（临时端口 + 双假账号）浏览器实测：弹窗默认全选、行勾选联动计数、头部全选/全不选切换、单选导出请求 `?uids=test-uid-2 → 200`、全选导出请求不带 `uids → 200`、成功后弹窗自动关闭。

## [1.13.0-panel] - 2026-10-11

### 新增

- **面板「导出」按钮（cockpit tools 兼容账号导出）**
  - 新增接口 `GET /panel/api/export/cockpit`（`internal/panel/export.go`）：把账号池导出为 cockpit tools 的 WorkBuddy 账号 JSON 格式（**纯数组**，字段与 cockpit `WorkbuddyAccount` 的 serde snake_case 序列化一致：`id` / `uid` / `nickname` / `access_token` / `refresh_token` / `token_type` / `expires_at`（毫秒）/ `domain`）。
  - 支持 `?uids=uid1,uid2` 选择性导出；`uids` 全部未命中时返回空数组（不静默回落全量，防止「想导单个却拿到整池」的误操作）。
  - 过期时间自动做 **秒 → 毫秒** 转换（本面板落盘为 Unix 秒，cockpit 口径为毫秒）；无效值省略字段，两侧导入均有兜底。
  - 响应带 `Content-Disposition: attachment` 附件头；日志只记录导出条数，**凭据不落日志**。
  - 与既有 `POST /panel/api/import/cockpit` 互为逆操作：导出体可直接再导入本面板，也可经 cockpit tools 的 WorkBuddy「JSON 导入」回灌其账号库（已对照 cockpit-tools 源码 `import_from_json` 验证兼容）。
  - 前端：顶部工具栏新增「导出」按钮（`index.html` + `app.js`），点击后经鉴权请求接口并触发浏览器下载 `workbuddy_accounts_<日期>.json`，toast 提示导出条数。
- **测试**：`internal/panel/export_test.go` 新增 5 组测试——鉴权（无 key / 错 key 一律 401）、空池合法空数组、字段契约（秒→毫秒 / id 前缀 / token_type / omitempty）、`uids` 过滤（子集 / 未命中 / 全量）、导出→导入结构回环。

### 变更

- 版本号 `1.12.0-panel` → `1.13.0-panel`（`cmd/server/main.go`）。
- README：Web 面板功能表、架构表与「添加账号」章节补充 cockpit 兼容导入 / 导出说明。

### 安全

- 导出接口挂在 `withAuth` 之后（与导入接口同级鉴权，`api_key` 非空时必须 Bearer 认证）；测试覆盖 401 / 200 两态。
