<p align="center">
  <img src="https://raw.githubusercontent.com/DGZSbot/ai-icon/refs/heads/main/WorkBuddy.png" alt="WorkBuddy2API" width="120">
</p>

<h1 align="center">WorkBuddy2API Panel</h1>

<p align="center">
  <b>简体中文</b> | <a href="README.en.md">English</a>
</p>

<p align="center">
  <b>把腾讯 CodeBuddy 账号变成 OpenAI 兼容 API 的多账号网关 · 附 Web 管理面板</b><br>
  Web 面板 · OAuth 浏览器登录 · 账号池轮转 · 熔断与冷却 · 会话粘性 · 定时签到 / 活跃 / 旅行 / 保活 · <b>成长任务一键完成（17/18）</b> · 回收站 / 标签 / 余额预警 / 定时备份 · 流式 / 非流式 · <b>OpenAI + Anthropic 双协议</b>（`/v1/chat/completions` + `/v1/messages`，后者含网关自执行的服务端 `web_search`）
</p>

<p align="center"><b>English</b>: A multi-account gateway that turns Tencent CodeBuddy (WorkBuddy) accounts into an OpenAI-compatible API, with a built-in web panel — account pool rotation, OAuth login, scheduled check-in / keep-alive, one-click growth tasks, soft-delete recycle bin, account tags, balance alerts and daily backups. It also speaks the <b>Anthropic Messages API</b> (<code>/v1/messages</code>) for Claude Code / ZCode, including a gateway-side <code>web_search</code> server tool that returns <code>server_tool_use</code> / <code>web_search_tool_result</code> blocks, and accepts mid-conversation <code>system</code> messages sent inside the <code>messages</code> array. Upstream free-tier queueing (error codes <code>6020</code>/<code>6021</code>) is treated as an upstream-wide condition rather than account rate limiting: rotation fails fast, no account is penalized, and the panel shows a dedicated "upstream queue busy" banner. Since <b>v1.16.0</b>, session-dead accounts are grouped with a one-click re-login flow (reusing the device OAuth flow), mass session-kill events trigger a banner + webhook alert, every RT rotation is audited with out-of-process double-spend detection, the <code>auths/</code> directory is guarded by a cross-host lease lock, scheduled keep-alive tasks are jittered to avoid burst fingerprints, and a smart keep-alive mode only refreshes tokens nearing expiry. Since <b>v1.19.1</b>, tool schemas that use <code>$ref</code>/<code>$defs</code> (the compressed form emitted by MCP clients such as ZCode) are dereferenced and inlined before being sent upstream — the upstream validator flattens tool schemas without resolving <code>$ref</code> and rejects such requests with <code>400 code=11133</code>; measured side-by-side, keeping <code>$ref</code> returns 400 while inlining returns 200, independent of the model. Only local references are resolved, cyclic references are left intact, and a 16-level depth cap prevents unbounded expansion. See <a href="#核心能力">核心能力</a> below (docs in Chinese).</p>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27.0-00ADD8?logo=go&logoColor=white&style=flat-square">
  <img alt="API" src="https://img.shields.io/badge/API-OpenAI_Compatible-412991?style=flat-square">
  <img alt="Deploy" src="https://img.shields.io/badge/Deploy-Single_Binary%20%7C%20Docker-2496ED?style=flat-square">
  <img alt="Transport" src="https://img.shields.io/badge/Transport-SSE%20%2F%20Streaming-0DBD8B?style=flat-square">
</p>

<p align="center">
  <img alt="License" src="https://img.shields.io/github/license/wjf1/workbuddy2api-panel?style=flat-square&color=94a3b8">
  <a href="https://github.com/wjf1/workbuddy2api-panel/releases"><img alt="Release" src="https://img.shields.io/github/v/release/wjf1/workbuddy2api-panel?style=flat-square&color=6366f1&display_name=tag"></a>
</p>

<p align="center">
  <img src="docs/screenshots/panel-accounts.png" alt="Web 管理面板 — 账号池总览（截图为全新实例的空态；账号池页提供统计卡、状态/标签/风险筛选与签到 / 保活 / 旅行等一键运维入口）" width="960">
</p>

---

## 📑 目录

- [使用声明（必读）](#使用声明必读)
- [项目简介](#项目简介)
- [核心能力](#核心能力)
- [🎯 成长任务一键完成（17/18）](#-成长任务一键完成1718)
- [🆚 与上游的差异](#-与上游的差异)
- [架构总览](#架构总览)
- [快速开始](#快速开始)
- [配置说明](#配置说明)
- [核心行为语义](#核心行为语义)
- [🖥️ Web 管理面板](#️-web-管理面板)
- [🔌 API 端点](#-api-端点)
- [请求级日志](#请求级日志)
- [部署运维](#部署运维)
- [安全与合规](#安全与合规)
- [常见问题](#常见问题)
- [关键断言 ↔ 代码出处](#关键断言--代码出处)
- [免责声明](#免责声明)
- [License](#license)

---

> **本项目是 [Sliverkiss/workbuddy2api](https://github.com/Sliverkiss/workbuddy2api) 的增强分支**（fork）。
> 上游仓库现已删除；本项目**已同步至上游删库前的最后一次更新**（`ea8b1e5`），此后由本分支独立维护演进。
> 在上游基础上重构了可视化运维层；差异概览见 [与上游的差异](#-与上游的差异)，上游设计的精巧之处（账号池调度、错误分类、提示词体系）原样保留，详见下文。

> ⚠️ **本项目仅限自用账号（签到 / 保活 / 个人工具接入），不支持同时也是禁止批量小号分发额度、二次打包或收费售卖。** 详见 [使用声明（必读）](#使用声明必读)。

## 使用声明（必读）

本项目（含上游 [Sliverkiss/workbuddy2api](https://github.com/Sliverkiss/workbuddy2api)，下同）的开发初衷只有一个：**方便个人管理自己的 CodeBuddy 账号**——自动签到、保活、给自己的本地工具提供一个 OpenAI 兼容入口。它是免费、开源、按「原样」提供的个人自用工具。

近期我们发现有人将本项目用于以下行为：

- **批量注册小号 / 收购账号，对外提供付费 API、共享池、代充等业务**；
- **二次加壳、捆绑卡密（授权码）售卖**，或以「公益服」「低价中转」等名义变相收费分发。

我们对上述行为**表达最强烈的反对**，并声明如下：

1. **一切商用 / 售卖行为与本项目及作者无关。** 本项目不授权、不支持、不参与任何面向公众的 API 售卖、账号池出租、卡密收费分发；行为人由此产生的一切后果（包括但不限于账号封禁、条款违约与法律风险）由其自行承担，与作者和贡献者无任何关系。
2. **批量注册与转售接口配额违反目标平台服务条款。** CodeBuddy / 腾讯系服务条款禁止批量注册账号及商业转售接口。上游仓库已删除、停止公开维护——我们无法断定具体原因，但此类滥用行为正在毁掉所有正常使用者的环境，请勿再消耗社区的善意。
3. **请勿购买任何「收费版」「卡密版」「公益中转版」。** 本项目永远免费开源。任何加壳、加密、捆绑收费的「版本」都是他人篡改的产物，与本项目无关；且此类分发无法审计，存在被植入后门、回传并窃取你 CodeBuddy 凭证的风险（`auths/` 中保存的是明文 accessToken / refreshToken）。**你付钱买到的不是本项目，而是把自己账号交给陌生人的机会。**
4. **关于开源协议的诚实说明。** 本项目基于 MIT 协议开源，协议允许自由使用与修改源码——这是开源的本意，我们不会收回；但 MIT 赋予的是代码层面的自由，**不赋予**以本项目名义宣传、售卖、捆绑分发，或要求作者提供支持与背书的权利。作者不为任何第三方分发版本提供支持、更新承诺或安全保证。
5. **作者保留止损的权利。** 若滥用行为持续，作者可能随时停止维护、关闭或删除仓库，且不另行通知。上游的今天可能就是本项目的明天，望自重。

如果你的用途是管理自己的账号，欢迎正常使用、反馈问题与提交 PR。

## 项目简介

WorkBuddy2API 是一个自托管的 **OpenAI 兼容反向代理网关**，将腾讯 CodeBuddy（`copilot.tencent.com`）账号包装为统一的 `/v1/chat/completions` 服务。

- 官方不提供 OpenAI 形态的开放 API，本项目通过 **OAuth 设备授权**（面板「添加账号」或 `login.sh`）获取账号凭证，在网关侧做 token 自动刷新、账号池调度与流量治理；
- 面向 **个人多账号** 场景：多账号共享、单号故障自动换号、冷却 / 熔断防止雪崩、会话粘性保证多轮上下文不跳号；
- 对客户端只暴露 OpenAI 兼容接口，现有 SDK / 前端 / 工具 **零改造接入**。

> ⚠️ 合规须知：本项目是**非官方**网关，使用 CodeBuddy 账号作为上游，**仅限本人授权账号、本机 / 私有环境测试**。详细边界见[安全与合规](#安全与合规)。

> 🛠 **要改代码请先看 [`docs/DEV-HANDOFF.md`](docs/DEV-HANDOFF.md)**：当前基线（HEAD / 测试耗时 / 最大文件）、按优先级排好的待办（含改哪里 / 怎么改 / 风险 / 验收）、必须遵守的测试与提交约定、以及踩过的坑（SSE 头并发、CRLF 与 gofmt、面板 embed 需重编译）。读完即可开工，不必重新摸底。

## 核心能力

| 能力 | 说明 |
|---|---|
| 🔑 **OAuth 一键登录** | `login.sh` 设备授权流程，自动落盘凭证并重启容器加载新账号 |
| 🔄 **多账号池** | 快过期积分加权 + 成本分层 + 加权随机选号，Top-5 候选 + 防惊群 |
| ⚖️ **每日限额护栏（1.17.0）** | 单号当日 Token 限量 / 当日积分限量 / 单模型当日 Token 限量三条护栏（各独立开关，CST 0 点自动解封，计数随状态持久化）；达限号自动切号、积分达限只接免费模型（免费/付费判定与「积分保底」同口径） |
| 🔀 **模型降级路由（1.17.0）** | `pool.model_fallback`：请求模型撞 6004 模型级限流时同号改用配置的等价模型继续服务（冷却记在原模型名下、降级不写持久状态、冷却到期自动回原模型）；全池该模型都在冷却时先降级再报错 |
| 🛡️ **熔断与冷却** | 429 软冷却 600s 起指数退避（封顶 `soft_rate_max`）、404 固定 60s 短冷却、402 硬冷却至次日 04:00、连续失败熔断、在途租约限流 |
| 🚦 **上游排队保护（1.15.5）** | 上游免费档排队（业务码 `6020 queue.waiting` / `6021 queue.full`）是**服务端队列水位**，与账号、模型都无关 → 归类为 `ErrUpstreamQueue`：**账号零惩罚、轮转 fail-fast**（命中处即终止轮转），门控激活期内后续请求**不发上游直接回 429 `upstream_queue_busy`**（不放大请求、不烧号），时长采信上游 `retry_after`（钳 15s–2m），任一请求成功即自动解除；面板与 `/status` 透出 `upstream_queue` 并显示「上游队列忙」横幅 |
| 🧲 **会话粘性** | 同一会话（`conversation_id`）尽量绑定同一账号，TTL 滚动续期，失败自动解绑，可镜像 Redis 防重启丢失 |
| ⏰ **定时任务** | 签到（09/21 点，末尾自动跑**连登管家**：兑换已解锁档位 + 抽完抽奖次数）+ 活跃上报（10 点，点亮连登 / 解锁领养 + streak 自检）+ 猫猫旅行（09/21 点，独立排程）+ token 保活（22 点），四类独立开关。**启动补跑（1.22.0）**：进程停机跨过当天时点后重启会补跑一轮，`runstamps.json` 去重保证反复重启不重复打上游 |
| 🔁 **会话失效恢复（1.16.0）** | 会话失效（12153 / 网关裸 401）的禁用号自动分类为「待重登」（`dead_kind`），行内一键**重登**（复用设备授权流，覆盖同 uid 凭证并复活）；10 分钟窗口内 ≥3 个号被判死 → 面板横幅 + webhook 告警；亚健康号显示 `session n/3` 连续判死计数；`probe_dead_hours` 可选定时探测死号、上游误吊销解除即自动复活 |
| ⏳ **不可续期识别与 AT 倒计时（1.27.0）** | 上游批量清 session 时打出的 **refresh token 已吊销、但 access token 仍未过期** 这一中间态（`renew_dead`）单独建模，与「已死待重登」区分开：面板行内显示「不可续期 · 剩余 N 天」（倒计时取 AT 的 JWT `exp`，是**上界**——实测有号在 exp 前 15 天就被边缘直接 401）。三个判死点（余额刷新 / 周期保活 / 请求内刷新）统一接入，refresh 成功即自动撤标记；状态持久化，重启不失忆。配合手动「全部保活」现在**覆盖禁用号**——可对已判死号当场问一次上游到底认不认，据此决定重登还是继续等 |
| 🕵️ **RT 轮换审计与双活防护（1.16.0）** | 每次令牌刷新按 sha256 指纹落 JSONL 审计（来源/主机/PID 自证，保留 7 天）；启动播种基准后，任何**进程外**的 RT 消费（另一台机器的部署副本 / 独立脚本）即触发「凭证双活」告警——这正是上游连坐吊销整条令牌链的最可疑成因；`auths/` 目录租约锁（异机新鲜租约默认拒绝启动）；定时保号任务按 `hash(uid+日期)` 抖动打散（默认 20 分钟窗口），消除整点齐射风控特征；`keepalive_mode=smart` 只刷临期账号（RT 恒 60 天滚动，全量日刷 ≈97% 冗余） |
| 🧵 **截断自动续写（1.22.0）** | 上游 `finish=length` 截断时同账号同模型续发、多段拼成**一条连续 SSE**（`[DONE]` 仍只一次、usage 跨段合并）；另有**断流盲重试**（上游偶发断流补一次）、**预告句救援**（`stop` + 尾部停在「……：」+ 工具会话 → 补写剩余）、**安全续写**（末条是工具结果却只写一句 → 只采纳工具调用，正文丢弃）、**流式空截断救援**（思考吃光预算 → 关思考重发）；客户端显式小额度 / 工具参数截断 / 已断连一律不续 |
| ⚡ **流式 + 非流式** | 出站强制 `stream:true`；SSE 帧按规范白名单重建（整流统一 chunk id，一条响应一个 id）；空闲 15s 自动发 SSE 注释帧 / Anthropic ping 事件保活（长思考推理不掉线）；非流式由本地聚合为单响应；1.24.0 起补齐 `stream_options.include_usage` 契约（上游缺 usage 帧时网关合成末帧，Codex/SDK 不丢 token 统计） |
| 🧠 **推理模型兼容** | DeepSeek 思维链注入（`thinking.type=enabled` + 默认档）、`reasoning_content` 多轮回填、effort 档位自动降级 |
| 💬 **系统提示词体系** | 网关自有提示词替换客户端 system（默认 `custom`），从源头消灭 system 来源的内容误报；`passthrough` 遇拦截自动降级重试 |
| 🗑️ **指纹脱敏** | 出站请求体黑名单指纹字段清洗（可关闭），与提示词体系两层叠加 |
| 🚧 **入站护栏（1.19.0）** | `server.max_body_mb` 请求体上限（超限在读 body 前拒绝，413 / `request_too_large`，不消耗选号与上游配额）与 `server.rate_limit_rps` 入站限流（令牌桶按 **TCP 对端**划分，429 + `Retry-After`，豁免 `/status` 与 `/healthz`）。两者均默认 `0` = 关闭，零行为变更 |
| 📊 **可观测** | 每请求一行表格日志（TTFB / token 速率 / uid）；`/healthz` 带 `service` 身份标识可接负载均衡 / 宿主探活；可选诊断监听 `server.debug_addr`（pprof + 低基数 `/metrics`，**独立端口**，默认关闭）；上游 `requestId` 与本地上游流水同列落台账 |
| 🧹 **出站瘦身（1.19.0）** | `features.strip_tool_metadata`：剥除 tool-call 块里的 `metaData`（traceId / traceparent / baggage 等纯观测字段），长对话可省数十 KB 上下文；默认 `false` = 报文逐字节不变 |
| 🧩 **MCP schema 兼容（1.19.1）** | 解引用 tools JSON Schema 里的 `$ref`/`$defs` 并内联展开、删除定义块。上游对 `tools[].function.parameters` 做扁平化校验、不解析 `$ref`，MCP 类客户端（ZCode 等）的压缩式工具定义会整体触发 400 code=11133；实测保留 `$ref` 返 400、内联后 200，与模型无关。仅解本地引用（远程 `$ref` 不拉）、循环引用保留原样、16 层深度硬上限、无 `$defs` 时报文逐字节不变 |
| 💊 **空回复救援** | 上游把 reasoning 与正文算在**同一** `max_tokens` 预算里，思考会独吞额度导致「正文 0 字节 + `finish=length`」的空回复（实测 `max_tokens` 100~300 全空）。网关检测到「额度耗尽但零产出」时**同额度关掉思考重发一次**，把预算还给正文；不放大客户端额度、每请求最多一次、失败即按原结果返回。仅 deepseek 系模型（其余模型上游不支持关思考），非流式路径生效 |
| 🛡️ **风控连坐保护** | 上游把「账号异常行为」（403 / 11140）判在**设备与出口**上而非单个账号——命中后继续换号只会把下一个号也送进去（同类项目实测过一次任务 7 个号全封）。本网关命中即就地停手，且 15 分钟窗内 ≥2 个不同账号被限就**暂停全池派发**（503 + `Retry-After`），不再拿账号去试；`upstream.restriction_hold_seconds` 配 0 可关闭全池暂停 |
| 🔒 **不安全绑定写保护（1.19.3）** | 监听非回环地址（`:7863` / `0.0.0.0`）且 `api_key` 为空时，写方法（POST/PUT/PATCH/DELETE）一律 405 并带 `Allow: GET, HEAD, OPTIONS`，只读方法放行——忘了配 key 也不会被局域网/公网经 `/v1` 白嫖账号、经 `/panel/api` 增删账号。配了 `api_key` 或监听回环时守卫完全旁路，零行为变更 |
| 💾 **状态持久化** | 池状态本地原子落盘 + Upstash Redis 异步镜像（可选），重启择新恢复 |
| ♻️ **回收站与定时备份** | 「移除账号」软删除进 `data/trash/`（默认保留 30 天，可恢复 / 彻底删除 / 过期自动清理）；每日整点自动备份 `auths/` + 池状态为 zip（保留 N 份轮转，**不含 config.json**），面板内可手动备份与下载 |
| 📈 **余额趋势与会员档位（1.17.0）** | 账号池「余额趋势」box：全池积分总和按小时采样 SVG 曲线（30 天窗口，观察「号在不在被薅」与消耗速率）；账号行昵称旁显示会员档位胶囊（计费摘要一天一次，失败不写结论） |
| 🏷️ **账号标签与预警** | 账号多标签（落盘随导出/导入往返）+ 列表按标签 / 关键字筛选；积分低于「积分保底线」的账号自动进面板预警横幅（与选号保底共用阈值，零上游请求） |
| 🧠 **OpenAI Responses 兼容（1.20.0）** | `POST /v1/responses`：**Codex CLI** 这类只认 Responses 协议的客户端直连。复用 Chat 主链路（转换型 ResponseWriter），不产生第二套调度逻辑；`input` 支持字符串与消息数组、`instructions`→system、`function_call` 历史项→`tool_calls`、内置工具剥离降级；响应 `output` 按 reasoning→message→function_call 排序、usage 转 Responses 口径、`finish=length` 标 `incomplete`；流式具名事件序列齐全 |
| 🩺 **静默失败修复三批（1.21.0）** | 三处「不报错但会默默变坏」的形态：① **传输层失败归因到出口而非账号**——拨号/DNS/TLS 失败发生在上游看到账号之前，原先把它们记进账号连败会把健康号拖进降权（上游同类项目实测 4 小时 196 次 URL 错误降权 13 个号），现改记 `direct:<域>` 出口，秒级退避（1s 起、封顶 15s、±25% 抖动），同一出口连续 4 次失败直接 503 快速失败；② **SSE 单行粘帧拆分**——上游偶发两 chunk 塞进同一 `data:` 行，客户端整轮解析失败，现按字节扫描（跟踪转义与括号深度）切成独立帧，每帧单独验 JSON 合法性，切不开就原样透传；③ **空 text 段出站补位 + 11151 分类 + reasoning 镜像**——上游对空 `text` 段整条拒绝且不可自愈，出站前就地补一个空格（只补值不删段），漏网时 fail-fast 400 不罚号；六家族模型把 `reasoning_content` 镜像进空的 `reasoning` 保证多轮一致性（绝不新建字段、不填占位） |
| 🪟 **Windows PE 版本资源（1.21.0）** | `scripts/gen-versioninfo.sh` 从 `appVersion` 派生并注入 VERSIONINFO（ProductName / FileVersion / CompanyName），CI 的 windows 矩阵项构建前自动执行。治国产杀软对「无签名、无版本资源、无产品信息」裸 Go 二进制的启发式误杀（火绒 `HEUR:VirTool/Obfuscator.a`）。syso 为 `_windows_amd64` 平台限定命名，linux/darwin 交叉编译不受影响 |
| 🤖 **Anthropic 协议兼容** | `POST /v1/messages`（+ `POST /v1/messages/count_tokens`）：Claude Code / ZCode 等 Anthropic 协议客户端直连；流式 SSE 事件序列（`message_start` / `content_block_*` / `message_delta` / `message_stop`）与非流式均支持，错误体同为 Anthropic 形状；`x-api-key` 与 `Authorization: Bearer` 双凭证任一命中；`messages` 内联的中途 `system` 消息（ZCode / Claude Code 形态）同样接受（1.15.2 起） |
| 🌐 **服务端 web_search（网关自执行）** | 客户端声明 `web_search_*` 工具时，检索由**网关代替上游执行**（so.com 抓取解析），回吐 `server_tool_use` / `web_search_tool_result` 块并支持一轮内多轮检索（`max_uses` 预算，缺省 8；耗尽自动撤工具 + 限额提示）；正文未引用来源时自动补 `Sources:` 列表；伪工具调用文本（全角竖线 DSML 标记 / `<tool_call>` 伪 XML）在流式与非流式路径一致清洗，不漏进正文 |
| 🖥️ **Web 管理面板** | 内嵌单页面板（明暗主题，弹窗 Esc 关闭、窄屏列自动降级、WCAG 对比度），账号运维 / cockpit 兼容账号导入导出 / 模型档位查询 / 在线改配置（热生效）/ 运行日志 / 积分任务，见 [Web 管理面板](#-web-管理面板) |

## 🎯 成长任务一键完成（17/18）

官方「成长计划」的 18 个成长任务中，**17 个可在面板上一键纯 API 完成**——无需安装官方客户端、无需人工交互，点一下「一键完成」即自动推进进度、等待异步计分落定并**自动领奖**。剩余任务展示操作指引。

### 任务覆盖与奖励

| 任务 | 奖励 | 一键完成方式 |
|---|---|---|
| `first_buddy` | +300c +8e | 解锁上报 → 同意协议 → 领养第一只 Buddy |
| `create_canvas` | +300c +5e | 设计画布创建事件组（Ardot 遥测） |
| `chat_5` | +100c | 对话活跃上报 ×5（自动补足差额） |
| `Model_chat_GLM5.2` | +100c +5e | glm-5.2 真实对话一次（发一条短消息） |
| `RichMeow_Chat` | +100c +5e +UR Buddy | 桌面端对话事件链（6 事件，含成功回执） |
| `Buddy_App` | +100c +5e | Buddy 应用「发现→进入→授权」事件链 |
| `Buddy_App_QQ` | +50c +5e | 企鹅教师助手进入事件链（与上一条共用） |
| `automation_1` | +100c +5e | 定时任务创建成功事件 |
| `Library_read` | +100c +5e | 资料库阅读点击（web 域上报） |
| `template_5` | +100c +5e | 模板使用事件组 ×5 |
| `playbook_prompt` | +100c +5e | 灵感案例「做同款」发送事件 |
| `expert_5` | +100c +5e | 真实专家召唤+使用链 ×5（专家市场拉真实专家 → 真实对话 → 使用事件） |
| `Expert_team_use_3` | +100c +5e | 专家团召唤+使用链 ×3 |
| `Hp_Appearance` | +100c +5e | 主题设置 + 皮肤生效事件 |
| `Expert_lighthouse` | +100c +5e | 轻量云专家召唤+使用链（真实对话 requestId，**可免费领一个月轻量服务器**） |
| `skill_1` | +100c +5e | 真实对话 + 技能加载事件（skill_info） |

**全新账号一键全做完 ≈ +1950 credits +78 能量**，其中仅数个任务涉及真实对话（`Model_chat_GLM5.2` 一条、`expert_5`/`Expert_team_use_3`/`skill_1` 各数条 fast-model 短对话），其余全部为行为事件上报，零对话消耗。

### 不可自动的 1 个

| 任务 | 原因 |
|---|---|
| `Expert_Philanthropy` | 需真实捐款（服务端领奖时校验捐赠回执，已实测无法绕过） |

### 实现原理（简述）

任务计分走 `/v2/report` 行为上报，但**不同任务认不同客户端指纹**：CLI 指纹（`www.codebuddy.cn`）、桌面指纹（`copilot.tencent.com` + `WorkBuddy/5.5.6` UA + `workbuddy-desktop` 事件族）、web 指纹（`www.workbuddy.cn` + `x-client-platform: web`）。网关为每类任务构造对应指纹的判据事件链（`internal/upstream/desktop.go`）；专家类任务额外要求真实专家 id 与真实对话回执（`internal/upstream/streak.go` 之外的 expert 序列）。上报 200 ≠ 计分——面板在执行后轮询任务进度，达标即自动调用 Web 域领奖接口。

> ⚠️ 行为事件按天幂等：重复点「一键完成」不会重复扣资源，已达标的任务自动跳过。

### 🧭 任务中心（面板新视图）

「任务中心」视图把散落的任务能力收拢成一处：

- **全账号任务扫描**：一键拉取每个账号的成长任务（未完成且可自动化的 19 项，含小程序口径的「校园日」与「小程序首对话」）+ 开学季待办，列表一目了然
- **执行队列**：把待办按账号排队执行——账号内串行（与单任务/一键完成共用互斥锁），账号间可选并发（1-3）；执行进度实时更新到每个条目
- **开学季独立状态卡**：每账号 5 任务（分享/桌面/对话×3/专家/学生认证）的状态矩阵 + 剩余抽奖次数，一键触发全账号闭环
- **日志分频道**：运行日志按「任务 / 对话 / 系统」三个频道筛选——对话流量再大，任务结果也不会被冲掉；日志条目带频道徽标与时间

<details>
<summary><b>🎒 开学季活动（5/5 全自动）</b>——活动期至 2026-09-24，已结束；逆向成果存档，点击展开</summary>

官方「AI 好 Buddy，开学有好礼」小程序活动的 5 个任务**全部纯 API 自动完成**（挂签到排程末尾，幂等）：

| 任务 | 奖励（每日） | 判据（已逆向） |
|---|---|---|
| 分享活动 | +100c +1抽奖 | `share-complete` 直调即点亮 |
| 桌面端体验（单次） | +100c +1抽奖 | viewed 激活 + 真实 chat + 桌面六事件链 |
| 和 AI 对话 3 次 | +50c +1抽奖 | viewed 后 3 条 `chat_request_send` 埋点（无需真实会话） |
| 召唤开学季专家 | +50c +1抽奖 | viewed 后 mp 事件链（召唤×3 + 对话） |
| 学生认证 | +100c | 需微信学生真实认证，不做 |

抽奖次数自动全部抽完。期间逆向成果（cf-connect 加密通道、mp 云对话全链路）记录在 `data/desktop-task-protocol.md` §8。

同一活动在成长任务中心还有两条**小程序口径**任务（`X-Client-Platform: miniprogram` 专属下发，默认列表不可见，各 +100c+5e）：

| 任务 | 判据（已逆向） |
|---|---|
| `school_season` 校园日 | mini `chat_request_send` + `activityId=school_open_day_2026`（无 activityId 不点亮；accept/claim 均要求 mp 头） |
| `Sequential_Tasks_1` 小程序首对话 | mini `chat_request_send`（无 activityId，服务端按 source=mini_program 指纹关联） |

任务中心扫描自动合并 mp 口径待办；accept 带**登记回读验证**（上游存在 200+OK 但未落账的形态，未生效自动重试一次）。

</details>

### 连登兑换与抽奖（自动）

成长中心连登档位（连续登录 7/14/28 天）兑换后发放积分 / 能量 / 补签卡 / **抽奖次数**，抽奖次数只能从兑换获得。网关把它挂在每日签到排程末尾自动跑闭环（见[定时任务](#定时任务)）：档位解锁当天自动兑换、有抽奖次数自动抽完，全程无需人工盯。

## 🆚 与上游的差异

本分支相对 [上游 master](https://github.com/Sliverkiss/workbuddy2api) 的增量（均已在真实多账号环境验证）：

### 新增

| 能力 | 说明 |
|---|---|
| **一键接入 Agent（1.26.0）** | 面板「模型能力」页新增入口：把网关的**全部模型一键写进本机 AI Agent 的配置文件**，不用逐个手输。首批支持 **Claude Code**（`~/.claude/settings.json` 的 `env` 块）、**Codex**（`~/.codex/config.toml`）、**ZCode**（`~/.zcode/v2/provider_config.json`）、**OpenCode**（`~/.config/opencode/opencode.json(c)`）、**WorkBuddy**（`~/.workbuddy/models.json`）。只改必要的键——注释 / 键序 / 缩进原样保留，写前自动留带时间戳备份、可一键还原，改动前可预览逐行 diff。两档能力：**配置片段**（任何访问方式可用，复制即可）与**直接写入**（仅本机回环请求可用；远程访问面板时自动降级为片段并说明原因——写入能力可读写本机配置含 api_key，故不对远程开放） |
| **一键自动更新（1.25.0）** | `internal/updater`：版本检查 → 下载 → **minisign 验签** → 试运行 → 替换 → 重启。公钥由 CI 构建期 `-ldflags -X main.updatePubKey` 注入（本地 `go build` 为空 = 拒绝 apply，仅可检查）；Windows 先试运行新二进制再替换（Smart App Control 兼容），旧版备份为 `.bak` 可回滚 |
| **凭据可选加密（1.25.0）** | 配置 `secret_key`（或 env `WB2A_SECRET_KEY`）后 `auths/*.json` 以 AES-256-GCM 信封落盘，不再含明文 token；**存量明文自动迁移**并清理明文 `.bak`。不配密钥保持明文（`auths/` 是插件可读契约，既有部署零回归） |
| **静态资源指纹缓存（1.25.0）** | `index.html` 始终 `no-cache`，其引用的 `logic.js` / `app.js` 注入 `?v=<内容 hash>`；匹配时 `immutable` 一年，无指纹走 ETag 协商 304，过期指纹强制回 `no-cache`——根除 go:embed 项目「升级后浏览器跑旧 JS、界面半新半旧」的经典问题 |
| **TTFT 三段分解（1.25.0）** | 请求归档新增 `own_ms`（网关自身）/ `retried_ms`（轮转累计）/ `upstream_ms`（末次上游往返），三者相加 ≈ `ttfb_ms`。延迟慢时一眼区分是网关、上游还是轮转烧掉了时间 |
| **密钥分组分发（1.24.0）** | `key_groups` 配置多组独立 API key（`{name, key, models, rpm}`）：每组可绑定组内模型白名单（chat 点名与 `/v1/models` 列表同时收窄）与组级 RPM 限流（组名单桶共享，超限 429 带组名与 Retry-After）；主 `api_key` 始终有效，面板保存后热生效 |
| **IP/模型双白名单（1.24.0）** | `models.whitelist` 模型白名单（热生效，非空 = 仅名单内可用，与 Hidden 黑名单叠加）；`server.allowed_ips` 来源 IP 白名单（CIDR/精确 IP，需重启，`/healthz` 与 `/status` 豁免、回环始终放行，非法条目启动 fail fast） |
| **扫码批量纳管（1.24.0）** | 添加账号弹窗「批量纳管」折叠区：一次发起 1..10 个 OAuth 授权会话，前端 3s 聚合轮询逐行显示等待/成功/失败，完成即落盘热加载（复用单号流程的签到/激活/余额刷新） |
| **Web 管理面板** | `internal/panel`，前端 go:embed 单文件进二进制，零外部依赖。账号池可视化（健康色条 / 积分量条 / 冷却倒计时）、积分到期分布（1.23.0：KPI 摘要卡 + 自定义 tooltip + 图例 solo/多选过滤 + 按金额排序与 ≤7 天视图）、单号运维、批量任务、日志查看、明暗主题 |
| **会话失效治理（1.16.0）** | 死号分组与一键重登（复用 OAuth 设备流）、批量判死告警（禁用 hook 单一收口 + `internal/alert` 横幅/webhook）、RT 轮换审计与外部双花检测（`internal/rotaudit`，指纹 JSONL + 进程外消费即告警）、auths 租约锁（`internal/authlease`，防同目录双实例）、定时任务抖动（消齐射特征）、smart 智能保活（按 ExpiresAt 按需轮换 + 失败退避）、死号探活（误吊销自动复活）。设计文档 `docs/DESIGN-v1.16.0.md` |
| **回收站 / 标签 / 预警 / 备份（1.14.0）** | 「移除账号」软删除进回收站（恢复 / 彻底删除 / 过期清理）；账号多标签落盘并随 cockpit 导出导入往返；低于积分保底线的账号进面板预警横幅；每日定时备份 auths + 池状态为 zip（可下载，不含 config.json） |
| **导出导入往返完整性（1.14.1）** | cockpit 兼容导出格式补全 `realm` / `device_token` 键：带设备风控头、显式 realm 标注的账号导出 → 导入全字段无损（端到端边界账号实测锁定；旧格式导入行为不变） |
| **导入格式兼容升级（1.14.2）** | 导入接口原生兼容**嵌套形账号文件**（`{"account":{...},"auth":{...}}`，即本面板 `auths/` 落盘格式）、扁平单对象与混合数组，并支持 **zip 整包上传**（自动解包内部 `*.json`，坏文件只记 errors 不阻断其余）与多文件一次选择；「导入 JSON」页签错误明细直接展示前 3 条 |
| **Anthropic 协议兼容层（1.15.0 / 1.15.2）** | `POST /v1/messages` + `POST /v1/messages/count_tokens`：Anthropic 请求 → 内部 OpenAI body → **复用既有 chatCompletions 管线**（挑号 / 轮转 / 超时 / WAF / 记账，不复制一份调度逻辑）→ 响应翻译回 Anthropic 形状（流式 SSE 逐帧改写）；服务端 `web_search` 由**网关自执行检索**（so.com 抓取解析）并回吐 `server_tool_use` / `web_search_tool_result` 块、多轮检索与 `max_uses` 预算、正文来源链接兜底；`x-api-key` 与 Bearer 双凭证（常量时间比较）；伪工具调用文本（全角竖线 DSML 标记 / `<tool_call>` 伪 XML）流式与非流式一致清洗；**1.15.2** 起接受 `messages` 数组内联的中途 `system` 消息（ZCode / Claude Code 形态，原位透传） |
| **请求指标与脱敏日志** | 面板展示完成成功率 / HTTP 成功率 / 平均耗时 / 最近请求，响应带 `X-Request-Id`；JSONL 只归档请求元数据，不写提示词、响应正文或凭证。请求记录表带**调用来源**（客户端 IP / User-Agent，按 `logging.request_client_info` 可关），支持按 IP / UA / 模型 / 账号 / 请求 ID 与结果筛选 |
| **浏览器内 OAuth 添加账号** | 面板「添加账号」按钮完成设备授权 → 凭证落盘 → **热加载进池（免重启）**，替代命令行 `login.sh` 流程；同弹窗「导入 JSON」支持 cockpit tools 账号批量导入（1.14.2 起兼容嵌套形 / 单对象 / zip 整包，可多选），顶部「导出」按钮反向导出 cockpit 兼容 JSON（`GET /panel/api/export/cockpit`） |
| **在线配置编辑（热生效）** | 面板直接改 `config.json`：API 密钥 / `soft_rate` / 脱敏开关 / 池参数 / 任务排程**立即生效**；装配期字段（listen 等）保存后提示需重启。写入采用深合并 + 原子替换，保留未知键 |
| **积分任务体系** | 任务列表 / 接受 / 领取接口 + 面板弹窗；「一键完成」覆盖 **17 个任务**（对话 / 领养 / 桌面行为链 / 模板 / 灵感案例 / 画布 / 专家召唤 / 技能尝鲜 / 主题 / 资料库 / 夜猫子等），推进进度、等待异步计分落定后**自动领奖**，纯 API 零客户端依赖 |
| **首启自动生成配置** | 目录下无 `config.json` 时自动生成推荐配置（含 `crypto/rand` 随机 `api_key`），双击即开 |
| **密钥管理建议** | 生产 / 非回环部署建议用环境变量 `WB2A_API_KEY` 覆盖配置文件（`config.json` 的 `api_key` 为明文落盘；env 优先级更高且不入盘）。启动时会校验密钥强度：样例值 `test_key` / 过短密钥在非回环监听下拒绝启动（回环仅 WARN），`WB2A_ALLOW_WEAK_KEY=1` 显式豁免 |
| **粘性会话内容回退** | 客户端不发 `conversation_id` 时，用 `system + 首条 user` 哈希派生会话键（`d-` 前缀），通用 OpenAI 客户端也能享受粘性 |
| **余额后台刷新** | `schedule.balance_refresh_minutes`（默认 10）周期查余额并更新池，冷却账号余额恢复自动解冻 |
| **模型能力透出** | `/v1/models` 附带 `supported_efforts` / `default_effort` / 积分倍率 / 输入输出上限等上游真实字段 |
| **安全加固** | 常量时间密钥比较（`internal/httpauth`）、CSP 与安全响应头、UID 白名单防路径穿越、前端属性转义修复 |
| **领养前置修复** | 上游 `travelAdopt` 缺 report 前置导致领养恒失败于 `first_buddy task not completed yet`；本分支修正后实测 +300 到账（3/3 账号） |

### 同步上游

**第一轮（fork 基线 `53ee3a1` → `9a87758`，34 个提交）**：四类任务独立排程、pool 文件拆分、12153 连续计数才禁用、429 `code=6004` 模型级限流收窄、11101 不罚号、请求体 413、DeepSeek 思维链、reasoning_content 回填、Codex 指纹脱敏、系统提示词体系、出站 UA 可配等。

**第二轮（`9a87758` → `ea8b1e5`，2026-09-14，只吸收底层）**：

| 上游改动 | 吸收内容 |
|---|---|
| 净化增强 | `tool_calls.arguments` 盲区修复（content=null 的工具调用轮此前完全漏净化）、裸 `11128` 反探测改写、桌面版身份句（逗号形态）漏网修复、反馈句整句改写 |
| 出站头族 | UA 对齐官方三段式 `WorkBuddy/<ver> WorkBuddy/<ver> CLI/<ver>`（默认 5.5.4/2.137.1，可配）；`X-IDE-*` 用量归属四头 + `X-Agent-Purpose`（`client_name` 配 `WorkBuddy` 即对齐官方桌面端）；`X-Device-Token` 设备风控头（auth 每号 / config / 文件三源）；`X-IDE-Version` 补齐 |
| 并发修复 | 客户端 IP 改按请求参数传递（消除共享字段竞态）；billing 单段 UA 形态 |
| 签到幂等 | `IsAlreadyCheckin` 识别"今天已签到"（code=10001/14001），调度日志不再把重复签到当失败 |
| 粘性按模型判活 | 会话绑定的账号被 6004 模型级限额后，换模型请求自动解绑重分配（治"限额后换不动号"）；`/healthz` 探活计入模型豁免形态（治"全号被单模型限流探活误报 503"） |
| report 增强 | `ReportChatActivity` 支持独立 `requestID`（同会话多轮上报各条可区分） |

未吸收（明确不做）：脚本体系（task_runner/school 脚本—我们已有更完整的纯 API 实现）、governance/CI workflow、成本账本选号（依赖 usage.credit 观测，收益待验证）。

> 上游仓库此后已删除，上述第二轮（`ea8b1e5`）即其**删库前的最后一次更新**，本分支已完整吸收。此后本仓库与上游不再有同步关系，演进以本仓库为准。

## 架构总览

```mermaid
flowchart LR
    Client["客户端 / SDK\nOpenAI 兼容请求"] --> H

    subgraph GWI["WorkBuddy2API 网关 :7863"]
        H["HTTP Handler\n鉴权 · 请求体上限 · 提示词改写 · 轮转"] --> P
        H --> S
        P["账号池\n快过期加权 · 成本分层 · 熔断 · 冷却 · 租约"] --> U
        S["会话粘性路由"] -.绑定镜像.-> REDIS
        T["定时调度\n签到 09/21 · 旅行 09/21 · 活跃 10 · 保活 22"] --> P
        U["上游 Client\nChatHTTP 流式 · 短 RPC"]
    end

    P -. "读凭证 (0600)" .-> AUTH[("auths/*.json")]
    P -. "状态镜像" .-> REDIS[("Upstash Redis\n可选")]
    U -->|"chat/completions (SSE)"| CB["CodeBuddy\ncopilot.tencent.com"]
    U -->|"billing / auth / growth"| CB
```

上游请求在出站前经历统一的改写管线（`internal/upstream/payload.go`）：强制 `stream:true`、`developer` 角色归一、tool_choice 归一、`image_url` 字符串兼容为 OpenAI 对象形态、DeepSeek 思维链注入、`reasoning_effort` 档位降级、`reasoning_content` 回填、指纹脱敏。

## 快速开始

> **三步跑起来（完整说明见下方四种部署方式）**
>
> ```bash
> # 1. 拉取并启动（镜像免克隆）
> mkdir -p auths data && cp config.example.json config.json
> docker run -d --name workbuddy2api -p 7863:7863 -e TZ=Asia/Shanghai \
>   -v ./auths:/app/auths -v ./data:/app/data -v ./config.json:/app/config.json \
>   ghcr.io/linguo2625469/workbuddy2api-panel:latest
>
> # 2. 健康检查（无可用账号时返回 503 属正常）
> curl -s http://localhost:7863/healthz
>
> # 3. 打开面板，点「添加账号」完成浏览器 OAuth 登录
> #    http://localhost:7863/panel/
> ```
>
> 拉起账号后即可把任意 OpenAI 客户端指向 `http://localhost:7863/v1`（密钥 = 你的 `api_key`）。
> 不想用 Docker？直接下载 [Release](https://github.com/wjf1/workbuddy2api-panel/releases) 的单文件二进制，同目录放 `config.json` 后运行即可。

### 环境要求

- **Docker + Docker Compose**（服务端部署方式，镜像内已含低权限用户与全部工具脚本）——或
- **Windows / macOS / Linux 直接跑单文件二进制**（无需 Docker，见下方「Windows 单文件运行」）
- 一个或多个已注册的 CodeBuddy 账号，用于 OAuth 登录
- 宿主机 Go ≥ 1.27（仅从源码构建时需要，与 `go.mod` 的 go directive 对齐）

### 方式〇：GHCR 镜像（免克隆免构建）

CI 会自动构建多架构镜像（`amd64` / `arm64`）并发布到 GHCR，`git clone` 之外的部署路径：

```bash
# 1. 准备配置与数据目录
mkdir -p auths data && cp config.example.json config.json
#    建议编辑 config.json 设置 api_key（或留空由程序自动生成随机密钥）

# 2. 拉取并运行
docker run -d --name workbuddy2api \
  -p 7863:7863 -e TZ=Asia/Shanghai \
  -v ./auths:/app/auths -v ./data:/app/data -v ./config.json:/app/config.json \
  ghcr.io/linguo2625469/workbuddy2api-panel:latest

# 3. 健康检查（无可用账号时返回 503）
curl -s http://localhost:7863/healthz
```

> **首次发布后须将包设为公开**：GitHub 仓库页 → Packages → `workbuddy2api-panel` →
> Package settings → Change visibility → Public，否则拉取需要 `docker login ghcr.io`。
>
> 镜像 tag 规则：`main` 分支推送 `latest` / `main` / `sha-xxxxxx`；打 `v*` tag 额外发布
> `1.2.3` / `1.2` / `1` 语义化版本；PR 仅构建验证、不推送。

### 方式一：Docker Compose（推荐服务器部署）

```bash
# 1. 克隆
git clone https://github.com/linguo2625469/workbuddy2api-panel.git
cd workbuddy2api-panel

# 2. 准备配置（compose 挂载此文件，缺失会导致容器启动失败）
cp config.example.json config.json
#    建议编辑 config.json 设置 api_key（或留空由程序自动生成随机密钥）

# 3. 启动（首次会构建镜像，约 1-2 分钟）
docker compose up -d --build

# 4. 健康检查（无可用账号时返回 503）
curl -s http://localhost:7863/healthz
# {"healthy":0,"total":0,"service":"workbuddy2api"}
```

启动后打开 **`http://localhost:7863/panel/`**，用面板「添加账号」完成登录（见下节）。

常用运维命令：

```bash
docker compose logs -f          # 跟踪日志
docker compose restart          # 重启
docker compose down             # 停止并移除容器（数据在 ./auths 与 ./data，不受影响）
```

### 方式二：Windows 单文件运行（无需 Docker）

```powershell
# 1) 下载 Release 中的 wb2api.exe，或从源码构建
bash scripts/gen-versioninfo.sh   # 注入 Windows 版本资源（治杀软误报，CI 同款）
go build -trimpath -ldflags="-s -w" -o wb2api.exe ./cmd/server

# 2) 直接运行：首次启动自动生成 config.json（含随机 api_key，日志打印一次）
.\wb2api.exe -config config.json

# 3) 浏览器打开面板添加账号
#    http://127.0.0.1:7863/panel/
```

exe 为**单文件自包含**（前端资源已 embed 进二进制），拷到任意 Windows 机器即可运行，只需保证 `auths/`（凭证）与 `data/`（状态）目录可写。

### 方式三：源码运行（开发调试）

```bash
go build ./...
go vet ./...
go test ./...                      # 完整测试套件
go run ./cmd/server -config config.json
```

构建全部二进制：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o wb2api ./cmd/server
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o signin_bin ./cmd/signin
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o login ./cmd/login
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o credit ./cmd/credit
```

### 添加账号（登录）

**方式 A：Web 面板（推荐，各平台通用，免命令行）**

打开 `http://127.0.0.1:7863/panel/`，点右上角「**添加账号**」：面板展示授权链接 → 浏览器完成登录 → 自动检测并落盘凭证 → **热加载进池（无需重启）**，顺带完成首次签到。

「添加账号」弹窗的「**导入 JSON**」页签支持批量导入账号 JSON，**可多选文件或直接上传 `.zip` 压缩包**（包内自动提取 `*.json`，跳过 `__MACOSX` 等无关文件；单个坏文件不阻断其余并逐条给出来源）。兼容三种账号形状：**cockpit tools 导出数组**（`uid` / `access_token` / `refresh_token` 必填）、**扁平单对象**、以及**本面板 `auths/` 落盘的嵌套形**（`{"account":{...},"auth":{...}}`，直接把手上的 `workbuddy-<uid>.json` 文件或压缩包拖进来即可），混合数组同样支持；导入后自动入池、签到 / 激活。反向操作：点顶部「**导出**」按钮打开导出弹窗，**勾选要导出的账号（单选 / 多选 / 全选）** 后导出为 cockpit 兼容 JSON（`GET /panel/api/export/cockpit`，后端亦支持 `?uids=a,b` 直接过滤），既能回灌 cockpit tools 的 WorkBuddy 账号库，也可再导入本面板做迁移 / 备份。

**方式 B：命令行脚本（仅 Linux / macOS，依赖 bash + python3）**

```bash
./login.sh
# 按提示在浏览器打开授权链接 → 回到终端确认 → 凭证落盘 auths/workbuddy-<uid>.json
```

`login.sh` 内置授权 URL 获取 + 浏览器登录 + token 轮询 + 首次签到 + 凭证落盘 + 容器重启，全程无 PKCE（state 由服务端签发）。账号池在容器启动时用 `auths/` 目录自动对齐，新增凭证文件即自动发现。

> Windows 用户请用方式 A（或 WSL）；`login.sh` 需要 python3。

### 验证

```bash
# 模型列表
curl -s http://localhost:7863/v1/models -H "Authorization: Bearer your-api-key"

# 账号状态（汇总 + 每账号详情，disabled 账号透出 disabled_reason）
curl -s http://localhost:7863/status -H "Authorization: Bearer your-api-key"

# 流式聊天
curl -sN http://localhost:7863/v1/chat/completions \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}],"stream":true}'

# 非流式聊天（本地聚合）
curl -s http://localhost:7863/v1/chat/completions \
  -H "Authorization: Bearer your-api-key" \
  -H "Content-Type: application/json" \
  -d '{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}],"stream":false}'
```

### 接入 Anthropic 协议客户端（Claude Code / ZCode）

网关同时实现 Anthropic Messages API（`POST /v1/messages`），Anthropic 协议客户端把 base URL 指到本网关、密钥填网关 `api_key` 即可：

```bash
# 非流式：x-api-key 与 Authorization: Bearer 两种凭证都认
curl -s http://localhost:7863/v1/messages \
  -H "x-api-key: your-api-key" \
  -H "content-type: application/json" \
  -d '{"model":"cn:deepseek-v4.1-flash","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}'

# 服务端 web_search：客户端声明 web_search 工具，检索由网关执行，
# 结果以 server_tool_use / web_search_tool_result 块回吐，正文附来源链接
curl -sN http://localhost:7863/v1/messages \
  -H "x-api-key: your-api-key" \
  -H "content-type: application/json" \
  -d '{"model":"cn:deepseek-v4.1-flash","max_tokens":2048,"stream":true,"system":"You are an assistant for performing a web search tool use.","messages":[{"role":"user","content":"搜索：等保测评 一密一用 密钥管理"}],"tools":[{"type":"web_search_20260209","name":"web_search","max_uses":8}]}'
```

- **Claude Code**：`ANTHROPIC_BASE_URL=http://127.0.0.1:7863`，`ANTHROPIC_AUTH_TOKEN=<api_key>`（或 `ANTHROPIC_API_KEY`）。
- **ZCode**：供应商选 Anthropic 协议，base URL 填 `http://127.0.0.1:7863`，密钥填 `api_key`。
- 模型名用 `/v1/models` 的 id（如 `cn:glm-5.2`、`cn:deepseek-v4-flash`）；`count_tokens` 为无 tokenizer 的估算（按请求 JSON 字节数 / 3 折算），仅用于客户端上下文管理的近似判断。
- **对话中途的 `system` 消息**（`messages` 数组内出现 `{"role":"system"}`，ZCode / Claude Code 用它承载中途注入的系统提醒）自 1.15.2 起受支持：按其在消息流中的原位置透传，不合并不重排；`content` 支持字符串与文本块数组。

## 配置说明

**`config.example.json` 是配置项最完整的参考**：每个字段、默认值与结构都能在其中找到，示例值一律是 `test_key` 之类占位符，**不含任何真实密钥**。下表为字段含义速查。

### 字段速查

| 字段 | 默认 | 说明 |
|---|---|---|
| `listen` | `:7863` | HTTP 监听地址。`:7863` 等价于 `0.0.0.0:7863`（全部网卡）；本机自用建议改 `127.0.0.1:7863` 收紧暴露面 |
| `api_key` | 空 | 网关鉴权密钥；**空 + 回环监听 = 不鉴权直接放行**（本机自用）。**空 + 非回环监听**（`:7863` / `0.0.0.0:7863`）= 只读模式：写方法（POST/PUT/PATCH/DELETE）一律 405，只读方法放行（v1.19.3 起）。公网 / 局域网部署必须设置 |
| `auth_dir` | `./auths` | 账号凭证目录 |
| `state_file` | `./data/state.json` | 账号池状态持久化文件 |
| `server.read_timeout` | `300s` | 入站请求读取（含 body 上传）总时长上限；大上下文/文件块经反代转发超时会 400 `read body: i/o timeout`；`0` = 不限制；改动需重启（#100） |
| `server.max_body_mb` | `0` | 入站请求体大小上限（MB）。`0` = 不限制（缺省，与历史行为一致）；配正值时超限请求在读 body 前被拒，返回 413（Anthropic 端点回 `request_too_large`），不消耗选号与上游配额 |
| `server.rate_limit_rps` | `0` | 入站限流速率（请求/秒，令牌桶按 **TCP 对端主机**划分）。`0` = 不限制（缺省）。只作用于 `/v1/chat/completions`、`/v1/models`、`/v1/messages`、`/v1/messages/count_tokens`，**不含 `/status` 与 `/healthz`**（监控/探活被限流会被误判成服务挂了）。超限返回 429 + `Retry-After`（Anthropic 面为 `rate_limit_error`）。与 `max_body_mb` 配套：一个管单请求多大，一个管单客户端多快 |
| `server.rate_limit_burst` | `0` | 令牌桶容量（允许的瞬时突发）。`0` = 取 `ceil(rps)`，至少 1 |
| `server.debug_addr` | `""` | 可选诊断监听（pprof + `/metrics`），空 = 不启动。**独立端口**而非挂主 mux：pprof 无鉴权，`profile` 能导出 CPU/heap 采样，heap 含请求体与账号 token。建议只绑回环，如 `"127.0.0.1:7864"` |
| `panel.package_detail_limit` | `5` | 积分构成页单账号默认展示的最早到期包数；其余未用完包与已用完包聚合折叠 |
| `logging.request_archive_enabled` | `true` | 请求元数据 JSONL 归档开关；不记录提示词、响应正文或 Authorization |
| `logging.request_retention_days` | `7` | 请求归档保留天数；超期文件在启动和周期清理时删除 |
| `logging.request_archive_max_mb` | `100` | 请求归档总容量上限（MiB）；超限优先删除最旧文件 |
| `logging.request_client_info` | `true` | 请求日志是否记录**调用来源**（客户端 IP + User-Agent）：写入 JSONL 归档、stdout 流水行与面板「运行日志」。IP 取 `X-Forwarded-For` 首段 / `X-Real-IP`，无代理头时回落 TCP 对端；UA 截断 200 字节。关闭后来源字段留空（IP 属个人信息，共享部署可关）。**热生效** |
| `logging.admin_audit_path` | 空 | **管理操作审计**日志路径（JSONL 追加写）。空 = 不启用。记录补跑排程等管理写操作的动作/目标/状态码/来源 IP/key 指纹（sha256 前 4 字节，**不落明文**）。写失败只记日志不影响业务。需重启 |
| `upstream.restriction_hold_seconds` | `1800` | **11140 风控连坐的全池暂停时长**。上游把「账号存在异常行为」判在设备与出口上而非单个账号，换号只会把下一个号也送进去。窗口（15 分钟）内 ≥2 个**不同**账号被限即暂停全池派发，期间请求回 503 + `Retry-After`。显式配 `0` = 关闭全池暂停（仍保留「命中即停手不换号」）。需重启 |
| `cooldown.soft_rate` | `600s` | 软限流（429 / 限流文案）冷却基数；同一账号连续触发按 2 倍指数退避 |
| `cooldown.soft_rate_max` | `2h` | 软冷却指数退避封顶 |
| `schedule.checkin_hours` | `[9, 21]` | 每日本地时区整点签到 + 余额查询解冻。空数组 / `null` = 未配置回落默认（不是禁用） |
| `schedule.travel_hours` | `[9, 21]` | 每日本地时区整点推进猫猫旅行状态机（领养 / 派出 / 领奖） |
| `schedule.activity_hours` | `[10]` | 每日本地时区整点对话活跃上报（点亮连登 + 解锁 `first_buddy`） |
| `schedule.keepalive_hours` | `[22]` | 每日本地时区整点刷新 token 保活 |
| `schedule.blackcat_hours` | `[23]` | 每日本地时区整点夜猫子补足（23:00–08:00 计数窗口） |
| `schedule.checkin_enabled` | `true` | 签到总开关；`false` 真正关闭 |
| `schedule.travel_enabled` | `true` | 猫猫旅行总开关（独立于签到） |
| `schedule.activity_enabled` | `true` | 活跃上报总开关 |
| `schedule.keepalive_enabled` | `true` | token 保活总开关 |
| `schedule.blackcat_enabled` | `true` | 夜猫子总开关 |
| `schedule.include_disabled_in_tasks` | `false` | 让**保号类**四任务（签到 / 活跃上报 / token 保活 / 余额刷新）对**已禁用**账号也执行——「禁用」只关选号，不停保号。`false`（默认）保持「禁用的跳过」 |
| `pool.model_fallback` | 空 | 模型降级路由表（1.17.0）：`{"请求模型": "等价模型"}`，6004 模型级限流时同号换等价模型重试；热生效 |
| `pool.daily_token_limit` / `pool.daily_credit_limit` / `pool.model_daily_token_limit` | `0` | 每日限额护栏三条（1.17.0，各自独立开关）：单号日 Token / 单号日积分（达限只接免费）/ 单号单模型日 Token；CST 0 点自动解封；热生效 |
| `schedule.jitter_minutes` | `20` | 定时保号任务时点抖动窗口（分钟，1.16.0）：每号按 `hash(uid+日期)` 分散到 `[0, N)` 执行，消除整点齐射风控特征；`0` = 关闭。**热生效**；手动按钮不受影响 |
| `schedule.keepalive_mode` | `smart` | token 保活模式（1.16.0）：`daily` 每日全量强刷（现状语义）；`smart` 只刷 `ExpiresAt` 距今 < `smart_keepalive_days` 的号（RT 恒 60 天滚动，推荐生产开启）。**热生效** |
| `schedule.smart_keepalive_days` | `14` | smart 保活阈值（天）；手动「全部保活」不受影响 |
| `schedule.probe_dead_hours` | `[]` | 死号探活时点（1.16.0，CST 小时；空 = 默认关闭）：对「待重登」类禁用号 refresh 探测，上游误吊销解除即自动复活 + webhook。需余额刷新循环开启驱动；探测请求本身有上游可见特征，自行权衡 |
| `notify.webhook_url` | 空 | 批量判死 / 外部轮换 / 死号复活事件的 webhook（1.16.0，通用 JSON POST，可接飞书 / Bark / 企微）；空 = 仅面板横幅不外发。**热生效** |
| `notify.mass_kill_accounts` / `mass_kill_window_minutes` / `cooldown_minutes` | `3` / `10` / `30` | 判死告警阈值 / 窗口 / webhook 冷却（分钟） |
| `auths.strict_lease` | `true` | auths 目录租约锁（1.16.0）：检测到异机新鲜租约时 `true` 拒绝启动（防 RT 双花连坐吊销），`false` 降级 WARN 放行；同机残留只 WARN（保护计划任务重启路径）。改动需重启 |
| `upstream.timeout_seconds` | `120` | 短 RPC（刷新 / 签到 / 余额 / 模型列表）总时长上限 |
| `upstream.header_timeout_seconds` | 回落 `timeout_seconds` | 聊天首字节前（响应头）上限 |
| `upstream.idle_timeout_seconds` | `300` | 聊天流中空闲上限（活跃续命，静默断流） |
| `upstream.user_agent` | 空 | 出站 User-Agent 覆盖（空 = 现状 `CLI/2.63.2 CodeBuddy/2.63.2`）。官网「使用端」列按出站 UA 服务端归因；官方 WorkBuddy 桌面 UA 为 `WorkBuddy/<version>`，需要时可配 |
| `features.sanitize_blacklist_fingerprints` | `true` | 出站请求体黑名单指纹脱敏 |
| `features.strip_tool_metadata` | `false` | 出站时剥除 tool-call 块里的 `metaData`（traceId / traceparent / baggage / rawResponse / 时间戳等约 20 个纯观测字段）。默认 `false` = 原样透传，出站报文与历史行为逐字节一致；开启后每条带工具调用的历史消息可省数十 KB 上下文（实测 39 个 tool-call 约 55–70KB）。只删 `tool.metaData` / `result.metaData`，`id`/`name`/`args`/`result.text` 与 `reasoning` 块不动。**开启前建议先用 `upstream.dump_dir` 落一份真实出站报文做 A/B**，确认上游不依赖这些字段做链路关联 |
| `models.hidden` | `[]` | 模型黑名单：不对外暴露的模型。裸名=两域都藏；`"cn:xxx"`/`"global:xxx"`=只藏该域。`GET /v1/models` 列表过滤 + `POST /v1/chat/completions` 点名拒绝（400 `model_unavailable`）。面板保存后热生效 |
| `models.aliases` | `[]` | 模型映射：条目 `"客户端名=真实模型名"`。键裸名=两域生效，带 `cn:`/`global:` 前缀只在该域生效（大小写不敏感）；值可带前缀跨域指向（`my-glm=global:glm-5.2`）。命中时出站 body 的 `model` 改写为真实名、响应回显客户端原发名；目标仍受 `models.hidden` 约束。面板保存后热生效 |
| `prompt.mode` | `custom` | 系统提示词模式：`custom` = 网关用自有提示词替换客户端 system；`append` = 开头连续 system/developer 块后插网关提示词（既有消息逐字不动）；`passthrough` = 透传客户端原始 system（降级重试仍切中性提示词） |
| `prompt.file` | 空 | 提示词文件路径；空 = 内置默认（约 2KB）；路径非空但不可读 → 启动报错 |
| `upstash.url` / `upstash.token` | 空 | 空 = 纯内存模式（Noop 降级，功能照常） |
| `pool.max_in_flight` | `3` | 单账号最大在途请求数（`0` = 不限） |
| `pool.max_in_flight_global` | `2` | global 域单账号在途上限（国际版 WAF 风控更紧，压低并发） |
| `pool.degrade_threshold` | `5` | 连败降权阈值：未知错误（ErrClient/传输层）连败 N 次临时出池 |
| `pool.degrade_cooldown` / `pool.degrade_cooldown_max` | `10m` / `2h` | 连败降权时长与上限钳制 |
| `pool.cost_explore_interval` | `30m` | costTier 条件探索窗口：免费层垄断且存在未知号时，每窗口把一个真实请求搭车改道给未知号（零新增上游请求；成功即毕业，失败走既有错误策略）。`0` = 关停 |
| `pool.credit_floor` | `150` | **积分保底**：账号余额低于该值时，对**实测收费**模型（tier 2，账本 6h 内有效观测）不再参与选号——防止收费模型把余额打穿、连免费模型都 402 冷却到次日签到（最坏约 11.5 小时不可用）。tier 0（实测免费）/ tier 1（无观测）**不受限**：保底保的是「留余额给免费模型用」，且 tier 1 若拦会让账本过期 / 重启清零的触底号死锁在「学不回来」。含会话粘性路径（粘性号触底则解绑换号）。全池触底且全 tier 2 时选号返回空（网关回 503），**不放行**。签到回血越过 floor 即刻自动恢复。`0` = 关闭 |
| `pool.breaker_threshold` | `3` | 连续失败触发熔断阈值 |
| `pool.breaker_cooldown` | `30m` | 熔断基础退避时长 |
| `pool.breaker_cooldown_max` | `6h` | 熔断指数退避封顶 |
| `pool.idle_weight_per_hour` | `0.5` | 闲置补偿：每小时未使用 +0.5 权重 |
| `pool.idle_weight_max` | `5.0` | 闲置补偿权重封顶 |
| `pool.prefer_expiring` | `true` | 快过期积分加权：窗口内仍有有效快过期批次的账号，选号权重 ×3（虚拟实例）；不按到期时间排序、与批次金额无关；是软偏好，弱于会话粘性与模型成本分层（#101） |
| `pool.expiring_soon` | `168h` | 快过期加权窗口：仅窗口内仍有有效批次的账号命中上述 ×3；窗口开大 → 命中账号变多、偏好被稀释；留空或 `0` 关闭 |
| `session_sticky.enabled` | `true` | 会话粘性路由开关 |
| `session_sticky.ttl` | `30m` | 会话绑定 TTL（滚动续期） |
| `session_sticky.gc_interval` | `5m` | 过期绑定 GC 周期 |
| `trash.retention_days` | `30` | 回收站保留天数：面板「移除账号」的凭证文件在 `data/trash/` 保留多久，过期自动清理；`0` = 永久保留（仅手动清空）。**热生效** |
| `backup.enabled` | `true` | 每日定时备份开关：把 `auths/*.json` + `state.json` 打包为 zip 落 `data/backups/`（**刻意不含 config.json**，内有 api_key 明文） |
| `backup.hour` | `3` | 每日触发备份的本地整点（0-23）；非法值回落 3。**热生效** |
| `backup.keep` | `7` | 备份保留份数（超出删最旧）；`0` = 不轮转。**热生效** |
| `search.enabled` | `true` | 服务端 `web_search` 工具总开关（`/v1/messages` 专用）：客户端声明 `web_search_*` 时由**网关执行检索**；`false` 时该工具静默忽略、模型照常作答（能力降级而非报错） |
| `search.max_results` | `5` | 单次检索回吐的最大结果条数（钳制 1..10，越界静默钳制） |
| `search.timeout_seconds` | `10` | 单次检索超时（钳制 1..60）；超时按「检索失败」回执（`web_search_tool_result_error`），不阻断整轮作答 |

### 上游超时语义（三段各归其位）

| 字段 | 作用对象 | 默认 | 行为 |
|---|---|---|---|
| `timeout_seconds` | 短 RPC（token 刷新 / 签到 / 余额 / 模型列表） | `120` | 总时长硬上限，到期报错走换号 / 熔断 |
| `header_timeout_seconds` | 聊天 SSE **首字节前** | `120` | 由 `Transport.ResponseHeaderTimeout` 约束；超时 = 换号重发 |
| `idle_timeout_seconds` | 聊天 SSE **流中空闲** | `300` | 活跃吐数据续命不掐；静默超时才断流释放租约 |

聊天流（`stream` true / false 均同）**没有总时长上限**：聊天使用 `Timeout=0` 的专用 client，长思考 / 长输出不会被掐断。

### 环境变量覆盖

加载顺序：JSON 文件 → `WB2A_*` 环境变量（变量非空才覆盖）：

`WB2A_LISTEN` · `WB2A_API_KEY` · `WB2A_AUTH_DIR` · `WB2A_STATE_FILE` · `WB2A_MAX_BODY_MB` · `WB2A_SOFT_RATE`(duration) · `WB2A_SOFT_RATE_MAX`(duration) · `WB2A_TIMEOUT_SECONDS` · `WB2A_HEADER_TIMEOUT_SECONDS` · `WB2A_IDLE_TIMEOUT_SECONDS` · `WB2A_USER_AGENT` · `WB2A_SANITIZE_FINGERPRINTS`(bool) · `WB2A_PROMPT_MODE` · `WB2A_PROMPT_FILE`

## 核心行为语义

### 系统提示词体系

客户端（Claude Code / Codex 等 CLI）会在 system prompt 注入固定模板句，上游内容审核按**逐字精确匹配**误杀合法流量（HTTP 400 + 审核文案）。网关提供两层防护，互不替代：

1. **提示词体系**（解决 **system / developer 来源**的误报）：由 `prompt.mode` 控制
2. **指纹脱敏**（兜底 **用户 / assistant 消息**里的指纹串）：由 `features.sanitize_blacklist_fingerprints` 控制

| 模式 | 语义 |
|---|---|
| `custom`（默认） | 出站前用网关自有提示词**替换**客户端 system / developer 消息（删除全部 system / developer，头部插入单条 system）；user / assistant / tool 消息逐字不动 |
| `append` | 开头连续 system / developer 块之后**插入**一条网关自有 system，既有消息（含客户端项目规范/工具约定）逐字不动——两者并用；降级期退化为 replace（带指纹原文重试只会确定性再撞 400） |
| `passthrough` | 透传客户端原始 system，不做改写 |

内置默认提示词约 2KB（`internal/prompt/defaultprompt.md`，嵌入二进制）。`prompt.file` 指向自定义提示词文件（自定义人格 / 人设）即整体替换内置默认；**留空 = 内置默认**，路径非空但不可读 → **启动报错**（fail fast，不会静默回落到内置默认）。

### 内容拦截误报与降级重试

`passthrough` 模式请求被上游内容策略拦截（HTTP 400 + `blocked by security policy` / `unapproved channel` / `illegal api invocation` 文案）时，判定为 system 指纹误报：**同请求内**换 Degraded 中性提示词重试一次；第二次仍被拦（用户内容本身触发审核）→ 走既有错误路径返回客户端，并如实报给调用方。

- 触发降级后持续到**次日 00:00 CST**（Asia/Shanghai）重置；降级期内 `passthrough` 请求直达中性提示词，不再先撞 400
- 降级状态是**进程内存态**，重启清零
- 内容问题非账号问题：`ErrContentBlocked` 不罚账号（无冷却 / 熔断 / 计错），由网关降级重试消化

### 错误分类与账号处置

上游错误由 `Classify` 统一分类（判定优先级：模型不存在 → 余额耗尽 → session 失效 / 账号级故障 → 账号积分耗尽 → 上游排队 → 限流状态码兜底），账号处置如下：

| 分类 | 触发条件 | 账号处置 | 恢复 |
|---|---|---|---|
| 余额不足 | HTTP 402 / body 含余额关键词 | 硬冷却到**次日 04:00**（本地时区） | 签到（09/21 点）余额恢复自动解冻 |
| 频控 | HTTP 429 / 限流文案（不限状态码） | 软冷却 `soft_rate`（600s 起，连续触发指数退避，封顶 `soft_rate_max`）。**`code 6004`（模型级）带「将在 … 重置」时**冷却到上游重置墙钟并豁免切模型（见[常见问题](#429-code6004模型级限流的冷却语义)） | 到期自动恢复 / 成功清零退避 |
| 上游排队 | HTTP 429 + code `6020`/`6021`（`queue.waiting` / `queue.full`，或对应文案） | **不罚账号**（服务端队列水位，与账号、模型都无关）；**轮转 fail-fast** 并在门控期内直接回 `429 upstream_queue_busy`、不发上游请求 | 门控到期（采信上游 `retry_after`，钳 15s–2m）或**任一请求成功**立即解除 |
| Session 失效 | body 含 `Offline user session not found` / `12153` | **连续 3 次**才永久禁用（一次 12153 多为临时抖动：网络 / 闪断 / refresh 竞态）；刷新成功 / 任意成功 / 手工复活清计数 | 人工重新登录（`login.sh`）或 `ReviveDisabled` 复活 |
| 上游 404 | HTTP 404 | 软冷却固定 60s（不随 `soft_rate`、不单独退避） | 到期自动恢复 |
| 服务端错误 | HTTP ≥500 | 喂连续失败计数，达阈值熔断 | 熔断到期 / 成功清零 |
| 请求体解析失败 | HTTP 400 + `Unmarshal chat params failed` / code `11101` | **不罚账号，且不轮转**（客户端畸形 JSON，换号照样 400）——立即透传原文回 **400** | 即时 |
| 模型参数被拒 | HTTP 400 + code `11133` / `model_param_invalid`（`extError.code=400001`） | **不罚账号，且不轮转**（请求参数不满足模型要求，换号照样被拒）——立即透传原文回 **400**，避免客户端对必然失败请求长退避重试 | 即时 |
| 内容拦截 | HTTP 400 + 审核文案 | **不罚账号**，`passthrough` 模式走降级重试 | 即时 |
| 客户端错误 | 其余 4xx / 业务 `code≠0` | 不处罚，换号重试 | 即时 |

请求体解析失败（`11101`）、模型参数被拒（`11133`）与内容拦截一样**不罚账号、且不轮转**：问题在请求内容而非账号健康，换账号会得到同样的拒绝，轮转只会烧健康号配额并把最终 503 丢回客户端（客户端据此判定可重试、长退避重试，表现为长时间无响应）。此类请求一律 fail-fast 透传上游原文回 400。网关不做请求体截断与预拦截，`11101` 均为客户端发来的畸形 JSON。

**熔断器**：所有冷却入口与 5xx 共用唯一连续失败计数器 `fails`；累计达 `breaker_threshold`（默认 3）触发熔断，退避 `breaker_cooldown × 2^retryCount`，封顶 `6h`；成功清零。

**软冷却指数退避**（与熔断器并存的第二条升级线）：软限流的**冷却时长**本身也按连续次数退避——同一账号连续触发软冷却时 `soft_rate × 2^(连续次数-1)`，封顶 `soft_rate_max`。计数 `soft_streak` 独立于熔断器的 `fails`，只在**成功**或**签到解冻**时清零，随 `state.json` 持久化。

### 选号策略

1. 过滤：禁用 / 冷却 / 熔断 / 在途占满账号不参与
2. 按模型实测成本分层，只保留当前最优层
3. 默认开启快过期积分加权（软偏好，不改排序）：

   - 在模型成本最优层内，`expiring_soon` 窗口内仍有有效快过期批次的账号，选号权重 ×3（`expiringVirtualSlots` 虚拟实例展开，会话粘性路径同口径）。
   - 不按到期时间排序、与批次金额无关：14 天后到期与 3 天后到期、1 分与几千分，只要在窗口内待遇相同。
   - 该偏好弱于会话粘性（绑定号健康则直接使用）与模型成本分层（按实测成本硬过滤）；已过期、零余额、无有效到期时间的账号不进入加权集。
4. 同一候选池内加权随机（快过期命中账号在上面的基础上 ×3）：

   `weight = credits 比例 ×10 + idleWeight`

   - `credits 比例` = 该号积分 / 候选集最大积分
   - `idleWeight` = `min(闲置小时 × idle_weight_per_hour, idle_weight_max)`，从未使用给满分
5. 防惊群：跳过 100ms 内刚被选中的账号；全冷却时从非禁用、非余额耗尽的软冷却 / 熔断账号中选最早到期者顶班

### 会话粘性

同一会话尽量复用同一账号，多轮对话不跳号：

- 会话键提取顺序：`metadata.conversation_id` → `metadata.conversationId` → `metadata.user_id` → 顶层 `conversation_id` → 顶层 `conversationId`（snake_case 优先于 camelCase）
- TTL 滚动续期（默认 30m），GC 周期 5m；绑定可镜像到 Redis（7 天 TTL）防重启丢失
- 请求失败自动解绑；成功后绑定跟随最终成功账号

### 定时任务

五类任务各自独立排程、各有开关，互不影响。容器时区由 `TZ` 控制（compose 默认 `Asia/Shanghai`）。

| 任务 | 开关（默认 true） | 时刻（默认） | 行为 |
|---|---|---|---|
| 签到 | `schedule.checkin_enabled` | `checkin_hours` `[9, 21]` 整点 | 签到 + 余额查询；余额恢复则解冻冷却账号。**末尾追加连登管家**（见下） |
| 活跃上报 | `schedule.activity_enabled` | `activity_hours` `[10]` 整点 | 对话活跃上报（`chat_request_send` 事件，必须含 `userId`）；点亮连登 + 解锁 `first_buddy`；每号每天 1 次 |
| 猫猫旅行 | `schedule.travel_enabled` | `travel_hours` `[9, 21]` 整点 | 独立排程：无猫领养 / `idle` 派出 / `arrived` 领奖 |
| 保活 | `schedule.keepalive_enabled` | `keepalive_hours` `[22]` 整点 | 全账号刷新 token；session 失效**连续 3 次**才自动禁用 |
| 夜猫子 | `schedule.blackcat_enabled` | `blackcat_hours` `[23]` 整点 | **先查任务进度再决定**：`black_cat` 未达标才在 23:00–08:00 计数窗口内补足 glm-5.2 短对话（每天 1 次累计 3 天，漏跑次日窗口自动补） |

#### 禁用账号与保号任务（`schedule.include_disabled_in_tasks`）

缺省 `false`：禁用账号被上述**签到 / 活跃上报 / 保活 / 余额刷新**四任务跳过，与选号过滤一致。

面板「禁用」的语义是「**不再参与选号**」，但这四类任务此前会一并跳过禁用号——被禁用的账号因此拿不到签到积分、不续 token、余额也不再刷新；而 `ReenableIfCredits` 明确不复活 disabled 账号，等于签到这条唯一的自动回血路径也断了，只能人工点「解冻」。

如果采用「**一次只放开一个账号、用禁用做流量开关**」的轮换方式（同 IP 多号怕触发风控），闲置待命的号恰恰是最需要签到的——把它设为 `true`，禁用号仍会签到 / 保活 / 刷新余额，**但依旧不参与选号**（`pool` 选号侧的 disabled 过滤不受本开关影响）。

> 该开关**只覆盖调度器的这四类任务**。猫猫旅行、夜猫子、连登管家（挂在签到末尾的 `RunStreakBonusNow`）与成长任务队列**仍按原样跳过禁用账号**——若也需要，请另行提出。

#### 暂停选号（账号级 `paused`，无需配置）

比上面的全局开关更常用的账号级入口：面板账号行的「**暂停选号**」按钮。暂停的账号：

- **退出选号**（含全冷却兜底），状态显示「已暂停选号」，点「恢复选号」即刻回池——不清冷却域、无需解冻或重登；
- **无条件照常保号**：签到 / 活跃上报 / 保活 / 余额刷新四任务照跑（不依赖 `include_disabled_in_tasks`）；
- **其余任务体系照常**：猫猫旅行（纯 RPC：状态/派出/领奖）、连登管家、成长任务队列与任务中心扫描/执行都照常参与——这些走的是上报/领奖接口，不发模型对话（个别任务动作自带一次真实短对话，如 `Model_chat_GLM5.2`，影响可控）；失败照常记错误行，不特殊处理；
- **唯一跳过的是夜猫子**：`RunNightChats` 逐条发真实 glm-5.2 对话，是任务体系中唯一「整任务都是模型对话」的，与「让位防风控」正面冲突。

这正是「一次只放开一个号、其余让位」轮换用法想要的粒度：让位的号不再承接**选号流量**，也避开夜间的对话补足；其余养号动作照常。与「禁用」的区别：禁用是终态（session/授权判死，需人工解冻，保号默认也停），暂停是运维临时态（账号健康，随时恢复）。状态持久化（state.json `paused` 字段），跨重启不丢；`disable`/`revive` 会一并清掉 `paused`。

#### 连登管家（签到排程末尾自动执行）

成长中心的连登档位（连续登录 7/14/28 天）兑换后发放积分 / 能量 / 补签卡 / **抽奖次数**，抽奖次数只能从兑换获得。管家在每日签到后自动跑一遍闭环（幂等，未解锁静默跳过）：

1. 查连登档位状态 → 已解锁（非 locked / 非 claimed）的档位自动**兑换**
2. 查抽奖次数 → **有次数自动全部抽完**，奖品记日志（`streak-bonus <uid>: 🎲 …`）

无需配置，跟随签到排程；到天数那天自动完成「兑换 → 抽奖」，无需人工盯。

**关闭定时任务**：用 `schedule.*_enabled: false` 显式关闭（四个都设 `false` 则调度器不空转，直接阻塞等待退出信号）。注意两点语义：

- **空数组与 `null` 表示「未配置 → 回落默认」**，不是「禁用」；真正关闭请用 `*_enabled: false`
- **禁用不会擦除小时配置**：`*_hours` 原样保留，改回 `true` 即恢复原时点；小时值必须是 0-23，非法值启动即报错
- 关签到会把「余额恢复即解冻」一起关掉，被硬冷却的账号只能等次日 04:00 自然到期

#### 活跃上报（独立排程）

对池内每个可用账号在 `activity_hours`（默认 `[10]` 整点）发送一条对话活跃上报（事件 `chat_request_send`，body 为数组，事件必须含 `userId`）：

- 一条上报同时点亮 growth 连登 + 解锁 `first_buddy` 任务（领养前置）
- 每号每天 1 次即可（单时点）：日活跃奖励按天去重，重复上报无额外收益
- `conversationId` 由网关生成（`wb2api-<ms>`），无需真实会话
- 限速：账号间间隔 800ms（与旅行同口径）
- **streak 自检**：上报成功后回读连登天数（只读 oracle），日志每号一行可 grep：`activity <uid>: streak days=N`。`days=0` 记 **warn**（`report OK but streak.days=0 (silent drop?)`，对应上游「200 但静默丢弃」）；回读失败记 warn 但不影响主流程（上报按天幂等，不重试，只观测）
- 手动诊断 / 补跑用 `python3 scripts/probe_active.py`（只读探测；写操作默认 dry-run，需 `--yes`）

#### 猫猫旅行（独立排程）

对池内每个可用账号在 `travel_hours`（默认 `[9, 21]` 整点）单趟推进一次，每趟只做一个动作，不轮询不等待。默认两趟闭环：9 点领昨日到站奖励并派出，21 点领当日到站奖励（`daily_limit_reached` 自动挡住二次派出）。

| 探测结果 | 动作 |
|---|---|
| 无猫（`buddy` 为 `null`） | 先同意协议（幂等），再尝试领养；过门槛则 +300 积分并获得猫 |
| `state=idle` 且今日未派出 | 派出 `location_id=4`（古镇客栈；4 个地点收益 / 时长区间相同，无最优解） |
| `state=arrived` | 领取到站奖励（带 `record_id`） |
| `state=traveling` / 今日已达上限 / 未知状态 | 跳过 |

- 领养门槛未达标时上游返回 HTTP 400，每账号每自然日只尝试一次（跨日重试，记录仅存内存）；门槛可用活跃上报解除
- 限速：账号间间隔 800ms
- 每自然日 1 次派出：按 CST（Asia/Shanghai）自然日重置，与容器 `TZ` 无关
- 失败隔离：单账号失败只跳过该账号当趟；401 不强刷（token 刷新交保活时点）

#### 余额后台刷新

**余额后台刷新**（`schedule.balance_refresh_enabled`，缺省开启）：每 `balance_refresh_minutes`（缺省 10）分钟并发查询全部账号余额并更新池内积分——两次签到时点之间 credits 保持新鲜，余额恢复的冷却账号也会自动解冻（语义同签到，但不做签到不刷 token）。面板「立即刷新」按钮也是全量刷余额；5 秒自动轮询只读内存，不打上游。

## 🖥️ Web 管理面板

内嵌式管理面板（`internal/panel`，前端 go:embed 单文件打进二进制，无外部构建依赖），服务启动后访问：

```
http://127.0.0.1:7863/panel/
```

鉴权与 API 同口径：`api_key` 非空时面板要求输入一次密钥（浏览器 localStorage 记住）；为空则直接可用。
界面支持**明暗主题切换**（首次跟随系统偏好，点击按钮两态翻转并记住选择），左侧导航分七个视图：

| 视图 | 功能 |
|---|---|
| **账号池** | KPI 概览行（账号总数 / 可用 / 需处理 / 积分余额）+ 到期风险 chip（点开为积分到期抽屉）+ 账号表：状态徽章（形状 + 文字 + 颜色三重编码：可用 / 冷却 / 已暂停选号 / 待重登 / 上游封号 / 已禁用）、积分量条、成功失败计数、用量摘要、行内主操作 + ⋯ 菜单（刷新余额 / 成长任务 / 管理标签 / 暂停选号 / 禁用账号 / 移入回收站，危险项置底）；筛选六态（含「需处理」）+ 四档排序、勾选批量（并发 2）、移除 8 秒撤销、行详情抽屉；余额趋势默认折叠于表后。窄屏转卡片模式（状态 / 积分 / 最近成功进卡片，触屏目标 44×44），全局运维动作收进「全部操作」菜单 |
| **添加账号**（顶部按钮） | 浏览器内完成 OAuth 设备授权（显示授权链接 + 自动轮询），登录后凭证落盘并**热加载进池，免重启** |
| **积分任务**（账号行内「任务」按钮） | 展示全部任务（进度 / 奖励分数与能量 / 状态）；「全部接受」批量报名；「一键完成」覆盖 **17 个任务**（推进进度 + 异步计分等待 + **自动领奖**，幂等可重复点）；其余任务展示操作指引 |
| **任务中心** | 全账号成长任务扫描 + 待办执行队列（账号内串行、账号间并发 1-3）+ 开学季独立状态卡 + 日志分频道，详见 [🧭 任务中心](#-任务中心面板新视图) |
| **模型与档位** | 实时查询上游：每模型的积分倍率、默认思考档、支持的档位（含「off（可关）」）、上下文长度与最大输出；若存在探测数据，最大输出列显示**实测上限与钳制告警**（见「探测模型真实输出上限」）。列表支持**按条件查询**：关键词（ID / 名称 / 描述 / 厂商，空格分词 AND）、域（CN / Global）、能力（工具 / 视觉 / 思考 / 默认）、思考档位、价格（折扣 / 限时免费 / 打折），以及按倍率、上下文、最大输出、ID 排序（表体限高可滚，表头吸附容器顶） |
| **积分构成** | 积分到期分布图（segment 高度 = 批次剩余积分，按账号分色）+ 顶部 KPI 摘要卡（7 / 14 / 30 天内到期 / 未用总量 / 7 天高危账号 TOP3，按 7 天占比染绿黄红）+ 图例单击 solo / Shift+点击多选过滤 + 自定义 tooltip（账号 / 包名 / 积分 / 占本行百分比 / 到期时刻）+ 按剩余天数 ⇄ 按金额排序与「仅看 ≤7 天」开关 |
| **用量** | 指标卡（请求数 / 总 token / 输入 token / 输出 token / 失败 / 平均延迟）+ Token 时序图（渐变柱、均值线、峰值标注；悬停显示「时间段 · 输入 + 输出 = 合计 · 请求次数」）+ 用量明细（按账号 / 模型 / 域切换）+ 积分扣除历史。**时间范围**支持 今天 / 近 24 小时 / 近 3 天 / 近 7 天 / 近 30 天 / 全部历史 / **自定义区间**（精确到分钟），卡片、表格与图表全部按同一窗口统计 |
| **配置** | 在线编辑 config.json：API 密钥、定时任务（四类任务时点与开关、余额刷新间隔）、账号池与流量治理参数、上游超时与 UA、提示词模式、脱敏/粘性开关、日志来源记录开关 |
| **运行日志** | **请求记录表**（时间 / 结果 / 模型 / 账号 / **来源 IP** / **User-Agent** / 耗时 / Token / 积分 / 请求 ID），支持关键词与结果筛选、读取条数，以及 今天 / 近 24 小时 / 近 7 天 / **自定义区间**等**时间范围**查询（由归档侧按时间取，不是筛已拉取的条目）+ 最近 500 行服务日志（按任务 / 对话 / 系统分频道，可开关自动滚动） |

**配置热生效**：保存配置后，`api_key`、`cooldown.soft_rate`、`features.sanitize_blacklist_fingerprints`、
`models.hidden`、`models.aliases`、`logging.request_client_info`、`pool.*`（熔断/在途/权重）、`schedule.*`（时点/开关/余额刷新间隔）**立即生效，无需重启**；
涉及进程装配期依赖的字段（`listen`、`auth_dir`、`state_file`、`upstream.*`、`upstash.*`、`session_sticky.ttl`）
保存后会提示"需重启进程生效"。配置写入采用「深合并且原子替换」：只更新面板表单覆盖的键，
用户手写的未知键与其余字段原样保留。

顶部「刷新」按钮 = 向上游全量查询真实余额并回写（5 秒自动轮询只读内存，不打上游）。

面板后端接口挂在 `/panel/api/*`（同一 Bearer 鉴权），可脚本化调用；账号运维操作均落到池既有入口（`Revive`/`Disable`/`Remove` 等），与 `/status` 观测口径一致。

**安全响应头**：面板页面与全部 `/panel/api/*` 响应统一带 `Content-Security-Policy`（`default-src 'none'`，脚本仅同源，`frame-ancestors 'none'` 禁嵌套）、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer` 等；前端脚本独立为同源 `app.js`，不含内联脚本与内联事件处理器。

**鉴权实现**：`internal/httpauth` 统一 server 与 panel 的 Bearer 校验，使用 SHA-256 摘要 + `subtle.ConstantTimeCompare` 常量时间比较（避免逐字节比较泄露密钥信息）；上游返回的 `uid` 经白名单校验（`[A-Za-z0-9_-]`，长度 ≤64）后才用于拼凭证文件名，防止路径穿越。

> ⚠️ 公网部署提示：服务自身只提供明文 HTTP，**请务必置于 HTTPS 反向代理之后**（Nginx/Caddy 等）并配置访问限流；仅本机或私有网络使用时可直接运行。

## 🔌 API 端点

| 端点 | 鉴权 | 说明 |
|---|---|---|
| `POST /v1/chat/completions` | Bearer（`api_key` 非空时） | OpenAI 兼容补全；流式/非流式；请求体默认不限制，`server.max_body_mb` > 0 时超限返回 413 |
| `POST /v1/responses` | Bearer（`api_key` 非空时） | **OpenAI Responses API 兼容层**（流式 / 非流式）：供 Codex CLI 等只认 Responses 的客户端。`input` 支持字符串与消息数组；支持自定义 function 工具（内置 `web_search_preview` / `file_search` / `code_interpreter` 剥离降级）；`finish=length` 回 `status: incomplete`；`previous_response_id` 忽略（网关无状态） |
| `POST /v1/messages` | `x-api-key` 或 Bearer（`api_key` 非空时） | **Anthropic Messages API 兼容层**（流式 / 非流式）：支持服务端 `web_search_*` 工具（检索由网关执行）、客户端自定义工具回传（`stop_reason: tool_use`）与图片块；错误体为 Anthropic 形状（`{"type":"error","error":{...}}`） |
| `POST /v1/messages/count_tokens` | `x-api-key` 或 Bearer（`api_key` 非空时） | token 数**估算**（无 tokenizer，按请求 JSON 字节数 / 3 折算） |
| `GET /v1/models` | Bearer（`api_key` 非空时） | 模型列表（纯动态拉取，缓存 10min；失败返回空列表 + 5min 负缓存）；每模型带 `context_length`/`max_output_tokens`（四级查找链：上游目录 → 内置知识表 → model.json 缓存 → models.dev）、`reasoning_supported_efforts`/`reasoning_default_effort` 思考档位及描述/标签/倍率等全字段（上游有返回时） |
| `GET /admin/tasks` | Bearer（`api_key` 非空时） | 列出可手动补跑的排程任务与当前运行态 |
| `POST /admin/tasks/{name}/run` | Bearer（`api_key` 非空时） | **手动补跑排程**：`checkin` / `activity` / `keepalive` / `travel` / `blackcat` / `streak`。立即回 202、后台执行；同一任务并发触发回 409；未知任务回 404 并列出已知任务 |
| `GET /status` | Bearer（`api_key` 非空时） | 账号状态汇总 + 每账号详情（积分/冷却/熔断/在途/粘性） |
| `GET /healthz` | 无 | 健康检查：有 healthy 且未占满账号返回 200，否则 503；响应带身份标识（见下） |

> 鉴权规则：仅当 `api_key` 非空才校验——OpenAI 端点认 `Authorization: Bearer <api_key>`，Anthropic 端点（`/v1/messages*`）额外接受 `x-api-key: <api_key>`（两者都走常量时间比较）；**`api_key` 为空时上述端点直接放行**；`/healthz` 恒无鉴权。

`/healthz` 响应示例（200 / 503 同结构，仅状态码与计数变化）：

```json
{"healthy": 2, "total": 3, "service": "workbuddy2api", "realm_servable": {"cn": true, "global": false}}
```

响应同时带 `X-Service: workbuddy2api` 头。这两个身份标识用于区分**本网关**与同端口上可能残留的其他服务——对方即使返回 2xx 也不会带该字段 / 头，宿主探测据此避免"假成功"。`realm_servable` 给出 `cn` / `global` 两域各自当前是否可服务（双域部署时用于分域告警，不影响上面的 200/503 判活语义）。

**宿主健康探测指引**：强校验（推荐）用 `/status` + `api_key`——只有持有正确 `api_key` 的本网关返回 200，其他服务返回 401 / 404；弱校验（不适合持 key 的负载均衡器）用 `/healthz` + `service` 字段判据（`/healthz` 恒无鉴权，`service == "workbuddy2api"` 才算命中本网关）。容器自带 `HEALTHCHECK` 用的就是弱校验（仅进程内自检，够用）。

### 流式行为细节

- 出站请求强制 `stream:true`；SSE 帧按 OpenAI 规范**白名单重建**（`reasoning_content` 保留、工具调用按 index 合并、未知字段剥离）
- 保证恰好一个 `data: [DONE]`（上游漏发时兜底补写）；空流先写一帧 `error` 再补 `[DONE]`
- 非流式请求由本地聚合完整 SSE 流为单 `chat.completion` 响应（含 `reasoning_content` / `tool_calls`）

### 上游端点

上游接口均为 CodeBuddy 官方 CLI / 插件使用的**非公开 / 逆向接口**，未见公开 API 文档；路径及 Host 以代码内常量为准（见文末出处表）。两类 base：

- **`copilot.tencent.com`**：聊天补全（SSE）、token 刷新、OAuth、模型列表、growth 域（旅行 / streak）
- **`www.codebuddy.cn`**：每日签到、余额查询、活跃上报

| 相对路径（绝对路径见出处表） | 方法 | 用途 |
|---|---|---|
| `chat/completions` | POST | 聊天补全（SSE） |
| `console/enterprises/personal/models` | GET | 动态模型列表 |
| `plugin/auth/token/refresh` | POST | token 刷新 |
| `billing/meter/daily-checkin` | POST | 每日签到 |
| `billing/meter/get-user-resource` | POST | 余额查询 |
| `report` | POST | 对话活跃上报（`chat_request_send` 事件数组，必须含 `userId`；点亮连登 / 解锁领养） |
| `plugin/auth/state?platform=CLI` | POST | OAuth 取授权 URL |
| `plugin/auth/token?state=` | GET | OAuth 轮询取 token |
| `plugin/login/account?state=` | GET | OAuth 取账号信息 |
| `activity/growth/buddy/agreement` | POST | 猫猫旅行：同意协议（幂等） |
| `activity/growth/buddy/first` | POST | 猫猫旅行：首次领养 |
| `activity/growth/buddy/info` | GET | 猫猫旅行：查询猫档案 |
| `activity/growth/buddy/travel/status` | GET | 猫猫旅行：旅行状态 |
| `activity/growth/buddy/travel/depart` | POST | 猫猫旅行：派出 |
| `activity/growth/buddy/travel/claim` | POST | 猫猫旅行：领奖 |
| `activity/growth/streak` | GET | 连登天数 + 兑换档位状态（活跃自检 / 连登管家） |
| `activity/growth/redeem` | POST | 连登档位兑换（`{tier, client_token}`；未解锁 403） |
| `activity/growth/lottery/summary` | GET | 抽奖次数查询 |
| `activity/growth/lottery/draw` | POST | 抽奖一次（`{client_token}`，消耗 1 次） |
| `activity/growth/tasks` | GET | 任务列表（含 reward_credit/reward_energy/progress） |
| `activity/growth/tasks/accept` | POST | 接受任务（`{"task_codes":[...]}`） |
| `activity/growth/tasks/<task_code>/claim` | POST | **领取任务奖励**（任务码在路径、无 body；**Web 域 `www.workbuddy.cn`**，非 CLI 域——这是领奖能成功的关键） |

出站请求统一携带 `CLI/2.63.2 CodeBuddy/2.63.2` UA（可被 `upstream.user_agent` 覆盖）；聊天请求带账号头（`X-User-Id` 等），**永不携带 `X-Refresh-Token`**（该头只出现在 token 刷新请求）。领奖请求额外带 `x-client-platform: web` 与 workbuddy.cn 的 Origin/Referer。

## 请求级日志

每个 `/v1/chat/completions` 请求结束时输出一行表格日志（stdout）：

```text
| #001 | 18:31:31 | deepseek-v4 | stream | 200 | uid=0851ce35 | TTFB=801ms | tok=60 | 23.5tok/s | total=2.6s |
```

| 字段 | 说明 |
|---|---|
| `#001` | 进程级请求序号 |
| `18:31:31` | 结束时刻 |
| `deepseek-v4` | 模型名（超 11 字符截断） |
| `stream` / `sync` | 请求模式 |
| `200` | 状态码 |
| `uid=0851ce35` | 账号 UID 前 8 位 |
| `TTFB` | 流式首帧耗时（非流式为 `-`） |
| `tok` / `tok/s` / `total` | 输出 token 数 / 速率 / 总时长 |

**敏感度**：日志不含任何 token 明文（详见[安全与合规](#安全与合规)），无落盘日志文件。

## 部署运维

### Docker 镜像

多阶段镜像（`golang:1.27-alpine` 构建 → `alpine:3.20` 运行）一次编译全部四个二进制并随镜像分发：

- **wb2api**（主服务）、**signin_bin**、**login**、**credit** + 脚本（`login.sh` / `signin.sh` / `credit.sh` / `scripts/probe_active.py`）
- 以 `app` 用户（uid 10001）运行，`app/auths` 与 `app/data` 预建
- 镜像内默认落 `config.example.json` 作为空配置（不含密钥），生产用挂载卷覆盖 `/app/config.json`
- 内置 `HEALTHCHECK`（`wget /healthz`，30s 间隔）

账号 / 数据通过 `docker-compose.yml` 卷挂载持久化：`./auths`、`./data`、`./config.json`。

### 自检（doctor，1.22.0）

排障第一步先跑自检，它一次性给出配置 / 监听与鉴权组合 / 账号池 / token 有效期 / 数据目录 /
状态文件 / 排程 的结论，末尾附单行 JSON：

```bash
# 只读到磁盘与内存，不刷 token、不触发任务——可对生产部署直接跑
./wb2api-doctor -config ./config.json
./wb2api-doctor -config ./config.json -json      # 只输出 JSON（脚本用）
./wb2api-doctor -config ./config.json -offline   # 跳过上游连通性探测
```

退出码：`0` 全绿 / `1` 存在 error 级问题 / `2` 配置加载失败。

### 工具脚本

| 脚本 | 用途 |
|---|---|
| `./login.sh` | OAuth 登录 → 落盘 auth → 重启容器 |
| `./signin.sh [auths_dir]` | 批量签到（过期先刷新） |
| `./credit.sh` / `./credit.sh -json` | 积分日报（美化 / 原始 JSON） |
| `python3 scripts/probe_active.py` | 活跃上报手动诊断 / 补跑（probe=只读 / report=单号上报 / unlock=单号领猫 / ALL=全池；写操作默认 dry-run，需 `--yes`） |
| `python3 scripts/probe_max_tokens.py` | 探测各模型**真实输出上限**（区分静默钳制与模型主动收尾），`--panel-out` 结果可直接进面板展示（见下节） |

二进制不在 git 中：脚本首次使用自动 `go build` 对应 `cmd/*`（Docker 镜像内已预编译）。

### 探测模型真实输出上限

上游 `/v3/config` 里的 `max_output_tokens` 是**声称值**，普遍虚高：实测 16 个 CN 模型中 8 个被
**静默钳制**（请求 `max_tokens` 更大也不报错，输出到真实上限即截断），最狠的声称 1M 实际 32K。
「模型与档位」视图因此支持在最大输出列叠加**实测标注**：

- 🔴 `32K ⚠ 钳制 12×` —— 实测被截断于 32K，声称值的 1/12（`finish=length` 判据，可信）
- 🟢 `48K ✓ / 64K ↑` —— 实测与声称一致 / 实际比声称更大
- ⚪ `≥40K` / `?` —— 满额未触顶（下界）/ 模型主动收尾未测出

实测值**不写死在代码里**——它来自探测工具写入的数据文件，上游调整后重跑一次即自动刷新：

```bash
# 在网关所在机器上（探测会真实消耗积分；单模型预算默认 600s，并行 4）
python3 scripts/probe_max_tokens.py   --base http://127.0.0.1:7863/v1 --key sk-xxx   --panel-out data/output_probes.json

# 断点续测 / 只测指定模型 / 预览计划
... --resume
... --models cn:glm-5.2 --panel-out data/output_probes.json
... --dry-run
```

文件落在 state 文件同目录（默认 `data/output_probes.json`，`data/` 已被 gitignore），面板
`GET /panel/api/model_probes` 只读透传，写入后**下次查询即生效，无需重启网关**；未探测的
模型不受影响。探测判据（两种停止的区分 / 提示词量级匹配 / 并行与时间预算）的设计细节
见脚本头部注释。

### 账号管理

- 多账号复制 `auths/workbuddy-<uid>.json` 即可，池启动时自动对齐目录
- Session 失效账号被禁用（`disabled_reason` 透出在 `/status`）后，可用 `./login.sh` 重新登录覆盖凭证；已持久化 `disabled=true` 的账号可在源码侧调用 `Pool.ReviveDisabled(uid)` 复活（`state.json` 中清除 `disabled` 标志）
- 备份 = `auths/`（凭证）+ `data/state.json`（池状态：积分 / 冷却 / 计数）；配置 Upstash 后状态另镜像至 Redis（7 天 TTL）

## 安全与合规

### 1. 凭据管理（auths）

- **位置**：`./auths`（`auth_dir` 可配），文件名 `workbuddy-<uid>.json`
- **内容**：明文 `accessToken` / `refreshToken` + 账号元信息（`account.uid` / `enterpriseId` / `nickname`）
- **权限**：容器内以 `app` 用户（uid 10001）运行；token 刷新由 `SaveAtomic` 以 `0600` 原子写回（tmp + rename）；`login.sh` 首次落盘遵循登录 umask，建议手动 `chmod 600 auths/*.json`
- **切勿提交 git**：`.gitignore` 已排除 `auths/`、`data/`、`backups/`、`config.json`、`*.key`、`*.pem`、`*.env`、`docs/` 及除 README 外的全部 `*.md` 工作文档

### 2. 网络暴露与日志敏感度

- 默认监听 `:7863`，compose 暴露 `0.0.0.0:7863`，**无内置 TLS**；公网部署必须设置 `api_key`，建议前置反代 / 内网
- **写保护兜底（v1.19.3 起）**：`listen` 为非回环地址且 `api_key` 为空时，非幂等方法（POST/PUT/PATCH/DELETE）一律 405 并带 `Allow: GET, HEAD, OPTIONS`——即使忘了配 key，局域网/公网也无法经 `/v1` 消耗账号或经 `/panel/api` 增删账号。设 `api_key` 后守卫完全旁路；`listen` 为 `127.0.0.1` / `localhost` / `::1` 时不受影响（本机自用零配置照旧）
- 请求日志字段：序号 / 模型 / 模式 / 状态码 / **uid 前 8 位** / TTFB / token 数——**不含** `accessToken` / `refreshToken` / `api_key` 明文（不读取 `Authorization` 头）
- 日志写 **stdout / stderr**（容器内进入 `docker logs`），代码无任何落盘日志文件

### 3. 发布来源与合规边界

- **无预编译 release**：仓库无 Release / tag，产物 = 源码自构建（Dockerfile 多阶段在本地构建时完成）
- 登录 / 签到 / 积分工具：`./login.sh` / `./signin.sh` / `./credit.sh`
- **无产物校验和**：`go.sum` 仅约束 Go 模块依赖；Docker 镜像由本地 `docker compose build` 生成，未引用第三方镜像
- 上游 CodeBuddy 属腾讯系商业产品，本项目是其**非官方 OpenAI 兼容网关**；使用其账号做 API 网关涉及目标平台服务条款与账号风险，作者不对账号封禁、条款违约或使用结果负责

### 4. 授权使用边界

- 仅限**本人授权账号**、本机 / 私有环境测试
- 不得共享、转售、违规分发，或用于违反目标平台条款的用途；**严禁批量注册账号做 API 业务、二次加壳或捆绑卡密售卖**——详见顶部[使用声明（必读）](#使用声明必读)
- 遵守 CodeBuddy 平台服务条款与所在地法律
- 妥善保管 `auths/`（明文凭证）与网关端口

## 常见问题

### 面板一片「429 rate limit」、全池账号几乎同时进冷却，是账号被限流了吗？

**大概率不是账号问题，是上游免费档排队**（1.15.5 起的处理，源自 2026-10-15 本机实案）。上游服务端队列积压时返回 `HTTP 429` + 业务码 `6020 queue.waiting` / `6021 queue.full`，响应带 `client_user_type:"free"`——这是**上游服务端队列水位**，与哪个账号、哪个模型都无关（同一时刻换 `cn:kimi-k3-1` 与 `cn:deepseek-v4.1-flash` 回的都是排队码）。

判定与处置：

- **看面板横幅**：`overview.upstream_queue` 激活时账号池上方显示「上游队列忙」横幅（含 `queue_position` / `queue_size` / `retry_after`），并明写「与账号无关、换号换模型都不绕过、无需手动解冻」。`/status` 同名字段亦可程序化判断。
- **看错误码**：客户端拿到的是 `429` + `code=upstream_queue_busy`（不是账号限流的 `rate_limit_exceeded`），`gateway_hint` 写着 `not an account problem`。
- **账号不受罚**：排队分类 `ErrUpstreamQueue` 对账号**零动作**（不冷却、不熔断、不喂连败），面板上这些号保持 `cooling=false`。
- **网关自动止损并自愈**：命中排队即终止轮转（不再换号放大请求），门控期内后续请求直接回 429、**不发上游请求**；门控时长采信上游 `retry_after`（钳 15s–2m），**任一请求成功即自动解除**——上游队列疏通后无需人工干预。

> 1.15.5 之前该码没有分支，落到 `status==429` 兜底被记成账号级限流：实案中 106 秒内 16/17 个账号各吃一次 429 全部进冷却（600s/1200s/2400s 阶梯），而真凶只是上游队列积压。

### 429 code=6004（模型级限流）的冷却语义？

上游 `429` + `code 6004` 是**该模型的使用量超限**（msg 通常带「将在 YYYY-MM-DD HH:MM:SS UTC+8 重置」），**不是账号整体被限流**。网关的处理：

- **冷却到上游重置时间**：msg 带「将在 … 重置」时，账号冷却 `until` 精确等于该墙钟（按 UTC+8 解释），并封顶 `soft_rate_max`（默认 2h）
- **切模型立即可用**：冷却由 6004 触发时会记录触发模型；同一账号改用**其他模型**请求时视为可用。同模型或未记录模型的冷却回到现状
- **退回指数退避**：6004 无「将在 … 重置」文案，或非 6004 的普通软限流 → 仍是 `soft_rate`（600s 起，连续触发指数退避，封顶 `soft_rate_max`）

### 多图会话请求体超限怎么办？

网关**默认不设请求体上限**（`server.max_body_mb` 缺省为 `0`）：任意大小的请求体都会完整读入并转发上游，超限类问题由上游自然返回错误——其响应信息量更大（能看到上游的真实策略），网关不以 413 提前拦截。若部署在公网、需要一道本地防线，把 `server.max_body_mb` 设为正值（如 `32`）即启用：超过上限的请求在读取 body 前就被 `http.MaxBytesReader` 拒绝，返回 413（Anthropic 端点回 `request_too_large`），不再消耗选号与上游配额。这是纯 opt-in 开关，改回 `0` 即恢复原行为。

**入站限流**（`server.rate_limit_rps`）与上面的体积上限是一对：一个管"单个请求多大"，一个管"单个客户端多快"。同样默认 `0` = 不启用。启发式起点：单机自用可从 `5`~`10` 起步（够正常对话与工具调用，又拦得住跑飞的脚本）。

两点设计取舍值得知道：

1. **限流维度是 TCP 对端地址，不是 `X-Forwarded-For`**。XFF / X-Real-IP 由客户端任意构造，按它限流等于让攻击者每请求换个伪造 IP 拿无限额度。代价是：部署在反向代理后面时所有请求的对端都是代理地址，限流退化为"全局 RPS 上限"——这是安全方向的退化（限不住单机，但一定能兜住总量），而"跑飞的脚本打满账号池"正是要防的主要事故。
2. **按 IP 而不是按 `api_key`**：本网关本来只有一个 key，按 key 限流等价于全局限流，起不到隔离作用。

- 多图/长上下文会话（历史图片每轮以 base64 重发，编码再膨胀约 37%）不会再撞网关侧 413
- 若上游真的返回 413/超限错误，网关按既有错误分类链路如实透传（不打码、不罚号——超限是请求侧问题）
- 客户端中途断流导致的半截 body 在读入阶段即报 `400 invalid_request`，不会把截断 JSON 喂给上游（issue #41 语义保留在读错误路径）

### Docker 部署登录后报「写入 auths/…json.tmp 失败： permission denied」？

容器以 `app` 用户（uid 10001）运行，而宿主机挂载的 `./auths`、`./data` 目录属主不是它——写凭证 tmp 文件被拒。三种解法任选（前两种均**无需 root 容器**）：

```bash
# 方案 1（推荐，非 root）：让容器以你自己的 uid 运行——挂载目录本来就是你建的
PUID=$(id -u) PGID=$(id -g) docker compose up -d --force-recreate
# 或写进 .env 文件长期生效（.env 已被 .gitignore 忽略）：
#   echo "PUID=1000" > .env && echo "PGID=1000" >> .env

# 方案 2：把挂载目录属主交给容器默认用户（需要 sudo）
sudo chown -R 10001:10001 ./auths ./data ./config.json

# 方案 3：compose 设 user: "0:0" 以 root 运行（NAS/群晖不便 chown 时用）
```

报错信息里自带这条指引；compose 的 `user` 已参数化为 `${PUID:-10001}:${PGID:-10001}`。

### 账号被 Disable 后如何恢复？

- **用 `./login.sh` 重新登录**覆盖凭证，重启后自动回池；
- 或源码侧调用 `Pool.ReviveDisabled(uid)` 清除 `disabled` 状态（`state.json` 同步刷新）。

### 系统提示词被内容策略误杀怎么办？

默认 `prompt.mode=custom` 已用网关自有提示词替换客户端 system，从源头消除大部分误报；用户 / assistant 消息中的指纹串由 `features.sanitize_blacklist_fingerprints` 清洗，两层叠加。`passthrough` 模式下首遇拦截会自动换 Degraded 中性提示词同请求重试一次。

### 如何让官网「使用端」列显示为 WorkBuddy？

官网「使用端」列按出站请求 UA 服务端归因。配置 `upstream.user_agent: "WorkBuddy/2.x.x"`（或环境变量 `WB2A_USER_AGENT`）即可改写全部出站请求的 UA；默认保持 `CLI/2.63.2 CodeBuddy/2.63.2` 现状（指纹净化考虑，可配而非改死）。

## 关键断言 ↔ 代码出处

| 断言 | 出处 |
|---|---|
| `prompt.mode` 默认 `custom` | `cmd/server/config.go:148` |
| 请求体默认无网关侧上限（`server.max_body_mb` = 0）；配正值时读 body 前套 `http.MaxBytesReader` 回 413 | `internal/server/handler.go` chatCompletions 读 body 段 · `requestBody()` |
| 出站强制 `stream:true` | `internal/upstream/payload.go:28` |
| DeepSeek 思维链注入（`thinking.type=enabled`） | `internal/upstream/thinking.go:110` |
| 默认 `reasoning_effort` 档位 = `high` | `internal/upstream/thinking.go:32` |
| `reasoning_content` 多轮回填（assistant 消息） | `internal/upstream/thinking.go:54` |
| Degraded 中性提示词常量 | `internal/prompt/prompt.go:25` |
| 降级触发与次日 00:00 CST 重置 | `internal/server/degrade.go:30`（Trigger）、`:46`（nextMidnightCST） |
| 6004 模型级限流 code 与重置时间解析 | `internal/upstream/client.go:127`、`internal/upstream/client.go:147` |
| `11101` / Unmarshal 失败不罚号 | `internal/upstream/client.go:114-115`；处理分支 `internal/server/handler.go:489` |
| 出站 UA 覆盖（空 = 现状 `CLI/2.63.2 CodeBuddy/2.63.2`） | `cmd/server/config.go:73`；接线 `cmd/server/main.go:96` |
| session-dead 连续阈值 3 才禁用 | `internal/pool/pool.go:249-253`（`sessionDeadThreshold`） |
| `ReviveDisabled` 人工复活 | `internal/pool/pool.go:951` |
| disabled 账号透出 `disabled_reason` | `internal/pool/pool.go:1162-1165` |
| 硬冷却至次日 04:00 | `internal/pool/pool.go:882`（`CooldownUntilTomorrow4AM`） |
| 软冷却退避封顶 2h | `internal/pool/pool.go:247`（`defaultSoftRateMax`） |
| Top-5 候选短名单 | `internal/pool/pool.go:584` |
| `activity_hours` 默认 `[10]` | `cmd/server/config.go:135` |
| 活跃自检回读 streak | `internal/scheduler/scheduler.go:227`（`checkActivityStreak`） |
| streak 端点 `activity/growth/streak` | `internal/upstream/travel.go:24`（常量）、`:139`（`GrowthStreak`） |
| Redis 粘性镜像 7 天 TTL | `internal/redisstore/redisstore.go:21` |
| 静态模型表含 `deepseek-v4-flash` 等 | `internal/server/handler.go:146` |

## 免责声明

本项目仅供学习和研究使用。使用者需遵守 CodeBuddy 服务条款，自行承担使用风险（包括账号封禁、条款违约等）。作者不对任何因使用本项目产生的直接或间接损失负责。

## License

本项目采用 [MIT License](LICENSE) 开源协议。

- 允许任意使用、复制、修改、合并、发布、分发、再授权及销售
- 再分发（源码或二进制形式）时，请保留原仓库的 MIT 版权声明与许可声明（如在 NOTICE 或 README 中注明原始出处 `https://github.com/Sliverkiss/workbuddy2api`）
- 本项目不授予任何上游（CodeBuddy / 腾讯）接口或服务的权利；使用者仍需自行遵守上游服务条款
