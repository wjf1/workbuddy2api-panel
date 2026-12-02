# LESSONS.md — workbuddy2api-panel

> 本文件记录**真实踩过的坑**，每条三段式：**加粗规则** + 为什么（证据 / 判据 / 症状）+ `Seen N×`。
> 规则被 3 天以上重复发现、或已变成稳定约束的，晋升进 `docs/code-standards.md`，这里只留索引。
> 格式参照 yetone/magpie 的 `LESSONS.md`（"Fix the class, not the sample"）。
> 素材主要来自 `HANDOFF.md` §6 的 27 条避坑记录，按「Agent 能否直接违反」重新分类。
>
> `<!-- reviewed-through: 工作区未提交 -->`

## 一、修一类，不修一个样本

### 上游 429 不等于账号限流

**`HTTP 429` 至少有两族语义，判定必须靠业务码而非状态码；改 `Classify` 的 429 分支时必须保持「`14018` 硬积分 → `6020/6021` 排队 → 通用 429 软限流」的先后序。**
`6004` 是模型级限流（可切模型绕过）；`6020` / `6021` 是上游**免费档排队**——与账号和模型都无关，切哪个都没用。排队码若落进 `status==429` 兜底会把全池逐个烧进冷却。**实案：106 秒内 16/17 个号全部冷却。**
新增 / 调整任何 429 分支都要同步 `TestClassify` 的反例（`6004` 不得被排队分支劫持、`200+排队码` 不得判排队）。排队门控是**进程内**状态（重启清零），与 `wafip.go` 同风格但不做多号取证。
`Seen 1×`（v1.15.5，2026-10）。→ 已晋升 code-standards「上游」。

### 状态码相同、语义相反的还有一整类

**任何"按状态码分类"的分支，都要先问"同一状态码下有没有语义相反的业务码"。**
上面的 429 是实案；同类还有 Anthropic 协议下 `200 + 排队码`（HTTP 成功但业务上在排队）。规则：分类函数的输入必须是 `(status, body)` 而不是 `status`，且每个分支都要有"为什么不是另一个"的反例测试。
`Seen 2×`（429 两族；200+排队码）。

## 二、前端「在但不显示」

### id 重名让自动化断言全绿假阳性

**新增 / 修改 HTML `id` 前必须先 grep 全文档查重；DOM 断言必须验证祖先链，不能只凭 `getElementById` 的存在性与内容判定通过。**
`id="expList"` 与页面既有隐藏元素重名，`getElementById` 恒取文档顺序第一个，账号行被渲染进被遮罩盖住的旧容器：用户看到空列表、点击无效，而计数 / 全选逻辑显示"正常"。三层自动化测试（handler 测试、JS 语法校验、DOM 内容断言）全绿假阳性，**连烧三个版本**（1.13.1~1.13.3）才靠真实鼠标点击 + `elementsFromPoint` + 祖先链检查定位根因。
`Seen 1×`（2026-10-11，但跨 3 个版本）。→ 已晋升 code-standards「前端」。

### 动态渲染"元素在但不显示"的排查顺序

**先查元素是否在预期容器里（祖先链）→ 再查是否被遮挡（`elementsFromPoint` 命中栈）→ 最后才怀疑 CSS 与脚本逻辑。**
1.13.2 / 1.13.3 两轮修复均未命中根因，就是因为一上来改缓存和渲染方式。
`Seen 3×`（1.13.2、1.13.3 两轮走错方向，1.13.4 才走对）。

### 脚本断言与真实点击矛盾时，相信真实点击

**真实浏览器点击后 DOM 不对，即使 curl 直打接口 200、单元测试全绿，也是真 bug。**
这是对上一条的补充：脚本断言能证明"数据到了"，不能证明"用户看到了"。
`Seen 2×`（1.13.x 系列；agent-account-hub 2026-12-01 网关卡片同构）。

### SVG `<title>` 只描述父元素

**想给多个图形分别配提示，必须把「图形 + `<title>`」一起放进各自的 `<g>`；挂成 `<svg>` 的并列子元素时浏览器只认第一个。**
判据用「真实事件命中的元素 → 祖先链里最近的带 `<title>` 的容器」，**不要用截图**（原生提示由浏览器 UI 层绘制，不进页面截图）。
`Seen 1×`（面板用量图）。

## 三、并发与数据竞争

### auth.Auth 并发读是数据竞争

**token / domain / expires / tags 等字段会被刷新线程或面板写回，读取必须走带锁访问器（`AccessTokenValue` / `RefreshTokenValue` / `DomainValue` / `TagsValue`）或 `Lock()/Unlock()` 成组读；直读字段是数据竞争。**
`export.go` 的 `cockpitAccountFromAuth` 是标准示例。
`Seen 1×`。→ 已晋升 code-standards「并发」。

### pool.Add 不落盘

**`pool.Add` 后 `state.json` 不一定存在——`upsertLocked` 不标记 dirty，要等首次状态变更（签到 / 余额 / 选号）才写。**
依赖「Add 后 state.json 必存在」的测试或备份逻辑需先触发一次状态变更（如 `SetCreditsDetailed`）或接受 zip 里无 state（`writeBackupZip` 已容错）。
`Seen 1×`。

## 四、口径与格式

### 毫秒 vs 秒

**cockpit tools 口径 `expires_at` 为毫秒；本面板落盘为 Unix 秒。导入 ÷1000，导出 ×1000，改任何一侧都要同步。**
嵌套形条目经 `auth.Parse`（秒）→ `nestedToCockpit` ×1000（≥1e12 视为已是毫秒不再乘）→ 主循环 ÷1000，全部收敛到 cockpit 毫秒中枢口径。
`Seen 2×`（1.14.x 两次）。

### auth 文件扁平形字段是 camelCase

**手写 / 造测试账号时写 `accessToken` / `refreshToken` / `expiresAt` / `uid` / `nickname`；写成 snake_case 会静默解析失败。**
排查先看启动日志 `loaded 0 account(s)` 这一行。
`Seen 1×`。

### uids 过滤语义

**`export/cockpit` 的 `uids` 全部未命中返回空数组**（非 4xx、非回落全量），前端据此 toast 提示；改动该语义需同步 `export_test.go`。
`Seen 1×`。

### 导入形状嗅探的边界

**`classifyAccountEntry` 判据 = 条目含 `auth` 或 `accessToken` 键 → 走 `auth.Parse`；否则必须含 `uid` 或 `access_token` 键；都没有报 `unrecognized format`。**
单负载请求硬错误直接 400，多负载才降级 `errors`——改语义先看 `importCockpit` 的 `single` 分支与 `roundtrip_test.go` 断言。
`Seen 1×`（1.14.2）。

## 五、环境与工具链

### Git Bash 会篡改 Windows 命令行参数

**`schtasks /query /tn xxx` 里的 `/tn` 会被 MSYS 当成路径转换；`.cmd` 批处理里的 `timeout /t 2` 会命中 Git Bash 的 `timeout` 而非 Windows 的 `timeout.exe`，报 `invalid time interval '/t'` 且静默不等待。**
稳妥做法：查计划任务用 `powershell -NoProfile -Command "Get-ScheduledTask -TaskName x"`，跑批处理用 `cmd //c "x.cmd"`，或先 `export MSYS_NO_PATHCONV=1`。部署脚本因此丢掉了等待步骤。
`Seen 1×`（2026-10-15 部署）。

### 中文请求体必须走 UTF-8 文件

**Git Bash 内联 `-d '中文...'` 会按 GBK 编码发出；一律写 `.json` 文件 + `--data-binary @file`。**
`Seen 1×`。

### Git Bash 的 `/tmp` 与 Node 不互通

**`curl -o /tmp/x.json` 之后 `node -e "readFileSync('/tmp/x.json')"` 报 `ENOENT ... F:\tmp\x.json`**（Node 按 Windows 语义解析）。跨两者传文件用相对路径或 Windows 绝对路径。
`Seen 1×`。

### 火绒「内容级」拦截二进制

**A 机上 1.19.3+ 的 PE 文件 1 秒内被删，换目录换后缀照样删，`.txt`/`.md` 正常存活——这是火绒对特定版本的内容级误报，不是目录级也不是后缀级。**
**症状**：任务报「启动成功」但服务不在、`server.log` 只有一行「拒绝访问」、exe 凭空消失。
**诊断手法（可复用）**：`echo hi > probe.txt`（应存活）对比 `cp <exe> probe.bin`（被删即内容级），再横向换版本 / 换目录二分。
**正确处置**：火绒 → 信任区添加部署目录。**此前把锅记在腾讯电脑管家上、并指望注入 PE 版本资源来治误报，两件事都不成立。**
`Seen 1×`（2026-11-12，排查 1 小时）。

### 停后台进程只按精确镜像名

**清理走查 / 测试进程用 `taskkill /F /IM wb2api-test.exe`（精确镜像名），绝不用 `wb2api*.exe` 通配——会连带杀掉生产的 `wb2api.exe`。**
TaskStop 停后台 bash 包装不会杀掉它启动的 exe 子进程，必须显式清理。
`Seen 1×`。→ 已晋升 code-standards「运维」。

### DSML 标记会毒化客户端与文档

**正文里的全角竖线 DSML 标记会被 Anthropic 协议客户端当成真实工具调用解析并触发 `Tool not found: web_search`。**
写文档 / commit message / 测试夹具时**不要粘贴该标记原文**（Go 源码用 `dsmlToken = "\uFF5C\uFF5C"` 拼装），否则自己的输出也会被解析成工具调用。
`Seen 1×`（v1.15.0，ZCode 客户端实测）。

### Windows 代理与探测假象

**`curl` 探测本机面板若不带 `-w` / `--noproxy`，401 / 无 body 时看起来像「服务没起」——先看 `:%{http_code}`**（面板 API 需带 key，`/healthz` 免鉴权）。
git 固化 `http.proxy=127.0.0.1:7900`，代理未启动时 clone / fetch 失败，用 `git -c http.proxy= -c https.proxy=` 临时直连；`gh` 读 `HTTP_PROXY` / `HTTPS_PROXY` 环境变量。
`Seen 2×`（2026-10-15 两次）。

## 六、测试

### 毫秒级真实等待吃掉测试时间

**测试里任何真实 `time.Sleep` / 退避等待都要在 `TestMain` 置 0 基数，否则用例数 × 等待时长会悄悄膨胀。**
`backoff.go` 的注释一直声称「TestMain 已置 0」，实际从未设置——16 个多轮转用例各白等 500ms，合计约 9s 占本包耗时大头。
`Seen 1×`。

### `Upstream` 为 nil 时不可调触达上游的 handler

**`panel.New(Config{...})` 起面板测试无需网络，但 `Upstream` 为 nil 时调用会触达上游的 handler（如 `importCockpit` 的签到 / 激活分支）会 nil panic。**
回收站 / 备份 / overview 测试用 `trash_backup_test.go` 的 `newTrashPanel`（真池 + 真目录）。
`Seen 1×`。

### 测试里的真实域名只是字符串——但现在有沙箱保证

**本仓库测试里出现 `copilot.tencent.com` / `workbuddy.ai` 等 30 余处真实域名，全是 httptest 假上游的 URL 字符串。2026-12 起由 `internal/testenv` 禁网沙箱保证它们只能打到本机。**
新包的 `TestMain` 写 `testenv.Main(m.Run)`；任何试图出网的请求在 DNS 前被拦并带 `[testenv]` 前缀。
`Seen 0×`（预防性；接入时 server / upstream / panel 三包全绿，证明现有测试确实没出网）。

### 门禁测试的字符串形式会随实现变

**改了资源的输出形式（如给 `<script src>` 注入 `?v=` 指纹），要同步更新断言字符串形式，但不能放松门禁意图。**
例：`TestIndexReferencesExternalScript` 原断言 `src="app.js"` 精确匹配，注入指纹后失配；改为正则匹配 `app.js(\?v=[0-9a-f]{6})?`，"必须外部引用"的意图不变。
`Seen 1×`（2026-12-01）。

---

## 已晋升到 code-standards 的（索引）

- 前端：id 唯一、祖先链断言、真实点击优先、CSP 无内联 → `docs/code-standards.md` §前端
- 并发：auth.Auth 带锁访问器 → `docs/code-standards.md` §并发
- 上游：429 分类先后序 → `docs/code-standards.md` §上游
- 运维：精确镜像名清理、备份不含 config.json → `docs/code-standards.md` §运维
