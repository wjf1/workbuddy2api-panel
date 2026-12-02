# AGENTS.md — workbuddy2api-panel

> 本文件是**索引**。改代码前按下面的指针读完对应文件，不要只看这里。

## 改代码前必读

| 要改什么 | 先读 |
|---|---|
| 任何代码 | `LESSONS.md`（真实踩过的坑，三段式：规则 → 证据 → Seen N×） |
| 任何代码 | `docs/code-standards.md`（稳定约束，表格：规则 \| 评审者看什么） |
| 架构 / 最近变更 / 待办 | `HANDOFF.md`（新会话接手第一份读这个；§6 仍有环境类避坑的完整叙述） |
| 上游接口对齐 | `docs/UPSTREAM-ALIGNMENT.md` |
| 版本历史 | `CHANGELOG.md` |

## 项目概览

CodeBuddy 账号池转 OpenAI / Anthropic / Responses 兼容 API 网关 + Web 管理面板（fork 增强分支，版本带 `-panel` 后缀）：多账号调度、签到、积分、模型限流分类、用量统计，面板嵌入 Go 二进制（`internal/panel` 前端 + `app.js`）。
当前版本以 `cmd/server/main.go` 的 `appVersion` 为准（CI 由它提取）。

## 构建与测试命令

Go >= 1.22.5（go.mod），运行时依赖仅 `redis/go-redis/v9`。

| 命令 | 作用 |
|---|---|
| `bash scripts/gen-versioninfo.sh && go build -ldflags "-s -w" -o wb2api.exe ./cmd/server` | 构建生产二进制（先注入 Windows PE 版本资源，CI 同款） |
| `go test ./...` | 全量测试（含 `internal/panel/frontend_test.go` 的 DOM 守卫：`node --check` + `TestIndexHTMLUniqueIDs`，无 node 时 skip——本机已装 node 必须跑） |
| `gofmt -l .` | 格式门禁（注释必须独立行） |
| `docker-compose up` | Docker 部署（data/ 卷持久化） |

CI（go-binaries.yml）：多平台 zip/tar.gz + checksums + 自动 Release。其 Release 标题 / 正文不合规范，推 tag 后必须 `gh release edit <tag> --title "vX.Y.Z: 中文摘要" --notes-file <对齐 CHANGELOG 的正文>`（本仓既有惯例）。

## 测试沙箱

`internal/testenv` 让 go test 永远不碰真实网络。新包的 `TestMain` 写：

```go
func TestMain(m *testing.M) { testenv.Main(m.Run) }
```

之后 `http.DefaultClient` 只能连本机；任何出网请求在 DNS 前被拦并带 `[testenv]` 前缀。已接入：`server` / `upstream` / `panel`。

## 提交与发布规范

- Conventional Commits + 中文描述，scope 常用 `panel:` / `docs:` / `docs(handoff):` / `chore(release):` / `fix(ci):` / `ci:`。正文写清跑了什么测试、哪个测试在无此改动时失败。
- 发布走 annotated tag：`git tag -a vX.Y.Z -m "vX.Y.Z: <中文核心摘要>"`（tag 版本取 `-panel` 前的主版本号）；推送后按上述惯例修正 CI Release 标题与正文。
- **新踩的坑写进 `LESSONS.md`**（三段式 + Seen 计数），重复 3 天以上的晋升到 `docs/code-standards.md`。
