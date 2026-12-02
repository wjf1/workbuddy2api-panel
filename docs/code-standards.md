# 代码标准 — workbuddy2api-panel

> 表格形式：**规则 | 评审者看什么**。从 `LESSONS.md` 晋升来的稳定约束都放这里。
> AGENTS.md 只引用本文件，不重复内容。

## Go

| 规则 | 评审者看什么 |
|---|---|
| `gofmt -l .` 必须为空；注释必须独立行（go1.22/1.27 对同行注释有分歧） | CI 门禁；任何未格式化的 diff |
| 中文注释与文档；注释写「为什么」 | 新增导出符号是否有说明动机的注释 |
| 涉及账号结构的语义变更必须同步对应测试断言 | `import` / `export` / `classify` 的钉死用例是否同步 |
| 任何"按状态码分类"的分支，输入必须是 `(status, body)` 且每个分支有反例测试 | `Classify` 的 `TestClassify` 反例覆盖 |
| 测试里真实 `time.Sleep` / 退避等待在 `TestMain` 置 0 基数 | 用例数 × 等待时长是否悄悄膨胀 |
| `Upstream` 为 nil 时不可调触达上游的 handler | 面板测试用 `newTrashPanel`（真池 + 真目录）或确保不触达上游 |

## 并发

| 规则 | 评审者看什么 |
|---|---|
| `auth.Auth` 字段读取必须走带锁访问器或成组 `Lock()/Unlock()` | grep `_test.go` 与非测试代码里是否有 `a.AccessToken` / `a.Domain` 直读；标准示例 `export.go` `cockpitAccountFromAuth` |
| `pool.Add` 后不保证 `state.json` 存在 | 依赖它的测试 / 备份逻辑先触发一次状态变更 |

## 前端

| 规则 | 评审者看什么 |
|---|---|
| 交互逻辑一律写 `app.js`，CSP 禁内联 `<script>` 与内联事件 | `TestIndexHTMLNoInlineScript` / `TestNoInlineHandlers` 门禁 |
| HTML `id` 全局唯一，新增前先 grep 查重 | `TestIndexHTMLUniqueIDs`；但别依赖事后修 |
| DOM 断言必须验证祖先链（`closest` / `contains`） | 不能只凭 `getElementById` 的存在性 |
| 动态渲染"在但不显示"的排查顺序：祖先链 → `elementsFromPoint` 遮挡 → 最后才怀疑 CSS/脚本 | code review 里是否一上来改缓存 / 渲染方式 |
| 脚本断言与真实点击矛盾时相信真实点击 | 交付前真实浏览器走查记录 |
| `app.js` 不得用裸 `confirm(`，迁移 `askConfirm` | `TestAppJSNoNativeConfirm` |
| SVG `<title>` 只描述父元素；多图形分别配提示要「图形 + `<title>`」放进各自 `<g>` | 面板 SVG 结构 |
| 静态资源走内容指纹缓存：`index.html` 始终 `no-cache`，js 带 `?v=` 匹配时 `immutable`，过期指纹回 `no-cache` | `index_assets_test.go` |
| 改资源输出形式后同步更新门禁断言的字符串形式，但不放松意图 | 断言变宽时是否仍能拦住原事故 |

## 上游

| 规则 | 评审者看什么 |
|---|---|
| 429 分类先后序：`14018` 硬积分 → `6020/6021` 排队 → 通用 429 软限流 | `Classify` 分支顺序；`TestClassify` 反例（`6004` 不得被排队劫持、`200+排队码` 不得判排队） |
| 上游调用只能打 httptest 本机地址 | 新包 `TestMain` 写 `testenv.Main(m.Run)`；出网请求带 `[testenv]` 前缀 |

## 运维

| 规则 | 评审者看什么 |
|---|---|
| 清理测试进程只按精确镜像名（`taskkill /F /IM wb2api-test.exe`） | 绝不出现 `wb2api*.exe` 通配 |
| 备份不含 `config.json`（内含 api_key 明文） | `writeBackupZip` 的文件清单；改此设计前重新评估泄露面 |
| `auths/*.json` 含 refreshToken，可选加密必须保持「不配密钥即明文」的插件契约 | `Parse` 探测 `enc` 信封自动解密；`SaveAtomic` 只在 `EncryptionEnabled()` 时加密；新增写入路径不得绕过 `safefile.WriteKeep` 的 `.bak` 清理 |
| 回收站 / 备份目录必须在持久化卷（随 `state_file` 同目录推导） | 自定义 `state_file` 时确认同目录持久化 |
| 口径：cockpit `expires_at` 毫秒 / 本面板 Unix 秒，导入 ÷1000 导出 ×1000 | 改任一侧是否同步另一侧与 `roundtrip_test.go` |
| auth 文件扁平形字段 camelCase（`accessToken` / `expiresAt`） | 造测试账号时写 snake_case 会静默失败（看 `loaded 0 account(s)`） |
| Git Bash 篡改 Windows 参数：`/tn` 变路径、`timeout /t` 命中 MSYS 版 | 用 `powershell Get-ScheduledTask` / `cmd //c` / `MSYS_NO_PATHCONV=1` |
| 中文请求体走 UTF-8 文件 `--data-binary @file`；Git Bash `/tmp` 与 Node 不互通 | 内联 `-d '中文'` 按 GBK 发出 |
| 文档 / commit / 测试夹具不粘贴 DSML 标记原文（Go 源码用 `"\uFF5C\uFF5C"` 拼装） | 否则 Anthropic 客户端会把它解析成工具调用 |
| 火绒对 1.19.3+ 二进制内容级误报：先加信任区，再谈版本资源 | 诊断：`probe.txt` 存活 vs `probe.bin` 被删 = 内容级 |
