package agentwire

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Agent 描述一个可被网关接线的 AI agent。
//
// 每个 adapter 只负责两件事：
//   - Snippet：给出「人工照抄也能用」的配置片段（第 1 期，纯前端复制）；
//   - Apply/Render：把需要的键写进 agent 自己的配置文件（第 2 期，真·一键）。
//
// 首批 5 个 agent 的落盘格式与目标键，取自 yetone/magpie 的 docs/reference.md
// Agents 表，并对照本机实际配置文件逐一核过：
//
//	Claude Code  ~/.claude/settings.json
//	Codex        ~/.codex/config.toml
//	ZCode        ~/.zcode/v2/provider_config.json
//	OpenCode     ~/.config/opencode/opencode.json(c)
//	WorkBuddy    ~/.workbuddy/models.json
type Agent struct {
	ID    string
	Name  string
	Files []string // 候选配置文件（按优先级；第一个用于新建）

	// Detect 判断该 agent 是否已安装（只看候选文件/目录是否存在）。
	Detect func(home string) bool
	// Render 按输入生成待写入的键值（不落盘），返回文件路径 → 新内容。
	Render func(home string, in Input) (map[string]string, error)
	// Snippet 生成给人复制的片段。
	Snippet func(in Input) string
}

// Input 是一次接线请求的全部参数。
type Input struct {
	BaseURL string // 网关根地址，如 http://127.0.0.1:7863
	APIKey  string // 网关 api_key（可为空 = 未启用鉴权）
	Model   string // 完整调用名，含域前缀，如 cn:glm-5.2
	Models  []Model
	Effort  string // 思考档位（Codex / Claude Code 用），空 = 不写
}

// Model 是网关模型目录里的一条（字段与 /panel/api/models 的输出口径一致）。
type Model struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Vendor            string   `json:"vendor"`
	SupportsToolCall  bool     `json:"supports_tool_call"`
	SupportsImages    bool     `json:"supports_images"`
	SupportsReasoning bool     `json:"supports_reasoning"`
	Efforts           []string `json:"supported_efforts"`
	MaxInputTokens    int      `json:"context_length"`
	MaxOutputTokens   int      `json:"max_output_tokens"`
}

// validate 校验输入，返回面向用户的错误文案。
func (in Input) validate() error {
	if strings.TrimSpace(in.BaseURL) == "" {
		return errors.New("网关地址为空")
	}
	if strings.TrimSpace(in.Model) == "" {
		return errors.New("未选择模型")
	}
	return nil
}

// v1 返回 OpenAI 兼容端点根（网关的 /v1）。
func (in Input) v1() string { return strings.TrimRight(in.BaseURL, "/") + "/v1" }

// key 返回写入 agent 配置用的密钥；网关未启用鉴权时给占位符，
// 因为多数 agent 不接受空 apiKey（会把它当成「未配置」而回退到官方端点）。
func (in Input) key() string {
	if strings.TrimSpace(in.APIKey) == "" {
		return "wb2api-no-auth"
	}
	return in.APIKey
}

// userHome 返回用户主目录。$HOME 优先（magpie 的 ZCode 条目特别说明 ZCode 在
// Windows 上也先读 $HOME），其次 os.UserHomeDir。
func userHome() string {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	if runtime.GOOS == "windows" {
		return os.Getenv("USERPROFILE")
	}
	return ""
}

// ── Claude Code ────────────────────────────────────────────────────────

// claudeCode 写 ~/.claude/settings.json 的 env 块：
// base URL 指向网关根（Claude Code 自己在后面拼 /v1/messages），
// 四个模型键（model / opus / sonnet / haiku）统一指向所选模型——
// 面板只让用户选一个模型，这样四档都走同一个网关模型，避免默认走官方端点。
func claudeCode() Agent {
	return Agent{
		ID:    "claude-code",
		Name:  "Claude Code",
		Files: []string{".claude/settings.json"},
		Detect: func(home string) bool {
			return isDir(filepath.Join(home, ".claude")) || isFile(filepath.Join(home, ".claude", "settings.json"))
		},
		Render: func(home string, in Input) (map[string]string, error) {
			path := filepath.Join(home, ".claude", "settings.json")
			doc, err := readOrEmpty(path)
			if err != nil {
				return nil, err
			}
			env := map[string]string{
				"ANTHROPIC_BASE_URL":             strings.TrimRight(in.BaseURL, "/"),
				"ANTHROPIC_AUTH_TOKEN":           in.key(),
				"ANTHROPIC_MODEL":                in.Model,
				"ANTHROPIC_DEFAULT_OPUS_MODEL":   in.Model,
				"ANTHROPIC_DEFAULT_SONNET_MODEL": in.Model,
				"ANTHROPIC_DEFAULT_HAIKU_MODEL":  in.Model,
			}
			if in.Effort != "" {
				env["CLAUDE_CODE_EFFORT_LEVEL"] = in.Effort
			}
			for _, k := range sortedKeys(env) {
				v, _ := json.Marshal(env[k])
				doc, err = SetValue(doc, []string{"env", k}, string(v))
				if err != nil {
					return nil, fmt.Errorf("写 %s 失败：%w", k, err)
				}
			}
			return map[string]string{path: string(doc)}, nil
		},
		Snippet: func(in Input) string {
			var b strings.Builder
			fmt.Fprintf(&b, "# Claude Code：写入 ~/.claude/settings.json 的 env 块\n")
			fmt.Fprintf(&b, "export ANTHROPIC_BASE_URL=%q\n", strings.TrimRight(in.BaseURL, "/"))
			fmt.Fprintf(&b, "export ANTHROPIC_AUTH_TOKEN=%q\n", in.key())
			fmt.Fprintf(&b, "export ANTHROPIC_MODEL=%q\n", in.Model)
			fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_OPUS_MODEL=%q\n", in.Model)
			fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_SONNET_MODEL=%q\n", in.Model)
			fmt.Fprintf(&b, "export ANTHROPIC_DEFAULT_HAIKU_MODEL=%q\n", in.Model)
			if in.Effort != "" {
				fmt.Fprintf(&b, "export CLAUDE_CODE_EFFORT_LEVEL=%q\n", in.Effort)
			}
			return b.String()
		},
	}
}

// ── Codex ──────────────────────────────────────────────────────────────

// codex 写 ~/.codex/config.toml：注册 [model_providers.wb2api]，
// 并把 model / model_provider 指过去。wire_api 用 chat —— 网关的 Responses
// 端点与 Codex 的请求形状不完全一致时，chat/completions 兼容性更稳。
func codex() Agent {
	return Agent{
		ID:    "codex",
		Name:  "Codex",
		Files: []string{".codex/config.toml"},
		Detect: func(home string) bool {
			return isDir(filepath.Join(home, ".codex")) || isFile(filepath.Join(home, ".codex", "config.toml"))
		},
		Render: func(home string, in Input) (map[string]string, error) {
			path := filepath.Join(home, ".codex", "config.toml")
			doc, err := readOrEmptyString(path)
			if err != nil {
				return nil, err
			}
			doc, err = TOMLSet(doc, "model_providers.wb2api", "name", TOMLQuote("WorkBuddy2API (wb2api)"))
			if err != nil {
				return nil, err
			}
			for _, kv := range [][2]string{
				{"base_url", TOMLQuote(in.v1())},
				{"wire_api", TOMLQuote("chat")},
				{"env_key", TOMLQuote("WB2API_KEY")},
			} {
				if doc, err = TOMLSet(doc, "model_providers.wb2api", kv[0], kv[1]); err != nil {
					return nil, err
				}
			}
			for _, kv := range [][2]string{
				{"model", TOMLQuote(in.Model)},
				{"model_provider", TOMLQuote("wb2api")},
			} {
				if doc, err = TOMLSet(doc, "", kv[0], kv[1]); err != nil {
					return nil, err
				}
			}
			if in.Effort != "" {
				if doc, err = TOMLSet(doc, "", "model_reasoning_effort", TOMLQuote(in.Effort)); err != nil {
					return nil, err
				}
			}
			return map[string]string{path: doc}, nil
		},
		Snippet: func(in Input) string {
			var b strings.Builder
			fmt.Fprintf(&b, "# Codex：写入 ~/.codex/config.toml\n")
			fmt.Fprintf(&b, "model = %s\n", TOMLQuote(in.Model))
			fmt.Fprintf(&b, "model_provider = %s\n", TOMLQuote("wb2api"))
			if in.Effort != "" {
				fmt.Fprintf(&b, "model_reasoning_effort = %s\n", TOMLQuote(in.Effort))
			}
			fmt.Fprintf(&b, "\n[model_providers.wb2api]\n")
			fmt.Fprintf(&b, "name = %s\n", TOMLQuote("WorkBuddy2API (wb2api)"))
			fmt.Fprintf(&b, "base_url = %s\n", TOMLQuote(in.v1()))
			fmt.Fprintf(&b, "wire_api = %s\n", TOMLQuote("chat"))
			fmt.Fprintf(&b, "env_key = %s\n", TOMLQuote("WB2API_KEY"))
			fmt.Fprintf(&b, "\n# 密钥走环境变量（Codex 只认 env_key）：\n")
			fmt.Fprintf(&b, "export WB2API_KEY=%q\n", in.key())
			return b.String()
		},
	}
}

// ── ZCode ──────────────────────────────────────────────────────────────

// zcodeProviderID 是面板往 ZCode 里写的 provider 标识。固定一个专用 id，
// 这样重复写入是幂等覆盖，而不是每次多长出一个 provider 条目。
const zcodeProviderID = "wb2api"

// zcode 写 ~/.zcode/v2/provider_config.json：在 providerConfigRules.providerRules
// 数组里 upsert 一个 providerId = "wb2api" 的条目（modelOrder / personalModelIds
// 列出模型），再把 wb2api 放到 providerOrder 首位。ZCode 的 schema 里 providerId
// 是 ZCode 自己的内建 provider 名，所以这里只能新增自定义条目并靠顺序让它排在前面。
//
// 关键取舍：ZCode 的模型 id 形态是 "<providerId>/<模型>"，而网关的模型 id 本身
// 带域前缀（如 cn:glm-5.2），拼起来是 "wb2api/cn:glm-5.2"，冒号不影响 ZCode 解析。
func zcode() Agent {
	return Agent{
		ID:    "zcode",
		Name:  "ZCode",
		Files: []string{".zcode/v2/provider_config.json"},
		Detect: func(home string) bool {
			return isDir(filepath.Join(home, ".zcode")) || isFile(filepath.Join(home, ".zcode", "v2", "provider_config.json"))
		},
		Render: func(home string, in Input) (map[string]string, error) {
			path := filepath.Join(home, ".zcode", "v2", "provider_config.json")
			doc, err := readOrEmpty(path)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(in.Models))
			for _, m := range in.Models {
				ids = append(ids, zcodeProviderID+"/"+m.ID)
			}
			// 至少保证所选模型在里面。
			sel := zcodeProviderID + "/" + in.Model
			if !contains(ids, sel) {
				ids = append([]string{sel}, ids...)
			}
			entry := map[string]any{
				"providerId":   zcodeProviderID,
				"providerName": "WorkBuddy2API (wb2api)",
				"config": map[string]any{
					"group":  "standard-personal",
					"access": map[string]any{"type": "api-key", "apiKey": in.key()},
					"api": map[string]any{
						"type":    "anthropic-messages",
						"baseUrl": in.v1(),
					},
					"personalModelIds": ids,
					"modelOrder":       ids,
				},
			}
			raw, err := json.MarshalIndent(entry, "", "  ")
			if err != nil {
				return nil, err
			}
			doc, err = UpsertArrayObject(doc,
				[]string{"config", "providerConfigRules", "providerRules"},
				"providerId", zcodeProviderID, string(raw))
			if err != nil {
				return nil, err
			}
			// providerOrder：wb2api 置顶（保留用户已有顺序，去掉旧的 wb2api）。
			doc, err = prependUniqueString(doc, []string{"config", "providerOrder"}, zcodeProviderID)
			if err != nil {
				return nil, err
			}
			return map[string]string{path: string(doc)}, nil
		},
		Snippet: func(in Input) string {
			var b strings.Builder
			fmt.Fprintf(&b, "# ZCode：写入 ~/.zcode/v2/provider_config.json\n")
			fmt.Fprintf(&b, "# 在 providerConfigRules.providerRules 里新增一个 providerId = %q 的条目，\n", zcodeProviderID)
			fmt.Fprintf(&b, "# 并把 %q 放到 config.providerOrder 首位。\n\n", zcodeProviderID)
			entry := map[string]any{
				"providerId":   zcodeProviderID,
				"providerName": "WorkBuddy2API (wb2api)",
				"config": map[string]any{
					"group":            "standard-personal",
					"access":           map[string]any{"type": "api-key", "apiKey": in.key()},
					"api":              map[string]any{"type": "anthropic-messages", "baseUrl": in.v1()},
					"personalModelIds": []string{zcodeProviderID + "/" + in.Model},
					"modelOrder":       []string{zcodeProviderID + "/" + in.Model},
				},
			}
			raw, _ := json.MarshalIndent(entry, "", "  ")
			b.Write(raw)
			b.WriteString("\n")
			return b.String()
		},
	}
}

// ── OpenCode ───────────────────────────────────────────────────────────

// openCode 写 ~/.config/opencode/opencode.json(c)：注册一个 openai-compatible 的
// wb2api provider（models 列出全部模型），再把 $schema 之外不动。
// OpenCode 的模型引用形态是 "<provider>/<model>"，所以默认模型写成 wb2api/cn:xxx。
const openCodeProviderID = "wb2api"

func openCode() Agent {
	return Agent{
		ID:    "opencode",
		Name:  "OpenCode",
		Files: []string{".config/opencode/opencode.json", ".config/opencode/opencode.jsonc"},
		Detect: func(home string) bool {
			return isDir(filepath.Join(home, ".config", "opencode"))
		},
		Render: func(home string, in Input) (map[string]string, error) {
			path := existingOrFirst(home, []string{
				filepath.Join(home, ".config", "opencode", "opencode.jsonc"),
				filepath.Join(home, ".config", "opencode", "opencode.json"),
			})
			doc, err := readOrEmpty(path)
			if err != nil {
				return nil, err
			}
			models := map[string]any{}
			for _, m := range in.Models {
				models[m.ID] = openCodeModelEntry(m)
			}
			if _, ok := models[in.Model]; !ok {
				models[in.Model] = openCodeModelEntry(Model{ID: in.Model, Name: in.Model})
			}
			prov := map[string]any{
				"type":    "openai-compatible",
				"baseURL": in.v1(),
				"apiKey":  in.key(),
				"models":  models,
			}
			raw, err := json.MarshalIndent(prov, "", "  ")
			if err != nil {
				return nil, err
			}
			doc, err = SetValue(doc, []string{"provider", openCodeProviderID}, string(raw))
			if err != nil {
				return nil, err
			}
			doc, err = SetValue(doc, []string{"model"}, mustJSON(openCodeProviderID+"/"+in.Model))
			if err != nil {
				return nil, err
			}
			return map[string]string{path: string(doc)}, nil
		},
		Snippet: func(in Input) string {
			var b strings.Builder
			fmt.Fprintf(&b, "# OpenCode：写入 ~/.config/opencode/opencode.json\n")
			cfg := map[string]any{
				"$schema": "https://opencode.ai/config.json",
				"provider": map[string]any{
					openCodeProviderID: map[string]any{
						"type":    "openai-compatible",
						"baseURL": in.v1(),
						"apiKey":  in.key(),
						"models":  map[string]any{in.Model: openCodeModelEntry(Model{ID: in.Model, Name: in.Model})},
					},
				},
				"model": openCodeProviderID + "/" + in.Model,
			}
			raw, _ := json.MarshalIndent(cfg, "", "  ")
			b.Write(raw)
			b.WriteString("\n")
			return b.String()
		},
	}
}

// openCodeModelEntry 把网关模型条目转成 OpenCode 的 models 条目。
func openCodeModelEntry(m Model) map[string]any {
	e := map[string]any{"name": nonEmpty(m.Name, m.ID)}
	opts := map[string]any{}
	if m.MaxInputTokens > 0 {
		opts["contextWindow"] = m.MaxInputTokens
	}
	if m.MaxOutputTokens > 0 {
		opts["maxOutputTokens"] = m.MaxOutputTokens
	}
	if len(opts) > 0 {
		e["options"] = opts
	}
	if m.SupportsToolCall {
		e["tool_call"] = true
	}
	modalities := map[string]any{"input": []string{"text"}, "output": []string{"text"}}
	if m.SupportsImages {
		modalities["input"] = []string{"text", "image"}
	}
	e["modalities"] = modalities
	return e
}

// ── WorkBuddy ──────────────────────────────────────────────────────────

// workBuddy 写 ~/.workbuddy/models.json：该文件是**顶层数组**（63 条实测），
// 每条一个自定义模型：{id, name, vendor, url, apiKey, supportsToolCall,
// supportsImages, supportsReasoning, reasoning.supportedEfforts,
// maxInputTokens, maxOutputTokens}。
//
// 注意：url 是完整端点（/v1/chat/completions），不是 /v1 根——与 Codex/ZCode 不同。
// 写入策略：按 id upsert，数组本身不动其他条目。
func workBuddy() Agent {
	return Agent{
		ID:    "workbuddy",
		Name:  "WorkBuddy",
		Files: []string{".workbuddy/models.json"},
		Detect: func(home string) bool {
			return isDir(filepath.Join(home, ".workbuddy")) || isFile(filepath.Join(home, ".workbuddy", "models.json"))
		},
		Render: func(home string, in Input) (map[string]string, error) {
			path := filepath.Join(home, ".workbuddy", "models.json")
			doc, err := readOrEmptyArray(path)
			if err != nil {
				return nil, err
			}
			// 全部模型都写进去（这正是「不用一个个手输」的核心价值），
			// 所选模型排在数组首位，方便 WorkBuddy 默认选中。
			list := make([]Model, 0, len(in.Models)+1)
			list = append(list, Model{ID: in.Model, Name: in.Model})
			for _, m := range in.Models {
				if m.ID != in.Model {
					list = append(list, m)
				}
			}
			for _, m := range list {
				raw, err := json.MarshalIndent(workBuddyEntry(in, m), "", "  ")
				if err != nil {
					return nil, err
				}
				doc, err = UpsertArrayObject(doc, []string{}, "id", m.ID, string(raw))
				if err != nil {
					return nil, fmt.Errorf("写模型 %s 失败：%w", m.ID, err)
				}
			}
			return map[string]string{path: string(doc)}, nil
		},
		Snippet: func(in Input) string {
			var b strings.Builder
			fmt.Fprintf(&b, "# WorkBuddy：把这些条目加进 ~/.workbuddy/models.json（顶层数组）\n")
			raw, _ := json.MarshalIndent(workBuddyEntry(in, Model{ID: in.Model, Name: in.Model}), "", "  ")
			b.Write(raw)
			b.WriteString("\n")
			return b.String()
		},
	}
}

// workBuddyEntry 构造 WorkBuddy 的一个模型条目。
func workBuddyEntry(in Input, m Model) map[string]any {
	e := map[string]any{
		"id":                m.ID,
		"name":              nonEmpty(m.Name, m.ID),
		"vendor":            nonEmpty(m.Vendor, "Custom"),
		"url":               in.v1() + "/chat/completions",
		"apiKey":            in.key(),
		"supportsToolCall":  m.SupportsToolCall,
		"supportsImages":    m.SupportsImages,
		"supportsReasoning": m.SupportsReasoning,
		"useCustomProtocol": false,
		"maxInputTokens":    m.MaxInputTokens,
		"maxOutputTokens":   m.MaxOutputTokens,
	}
	if m.SupportsReasoning && len(m.Efforts) > 0 {
		e["reasoning"] = map[string]any{"supportedEfforts": m.Efforts}
	}
	return e
}

// ── 注册表 ─────────────────────────────────────────────────────────────

// Agents 返回首批支持的 agent（顺序即前端展示顺序）。
func Agents() []Agent {
	return []Agent{claudeCode(), codex(), zcode(), openCode(), workBuddy()}
}

// Lookup 按 id 取 agent。
func Lookup(id string) (Agent, bool) {
	for _, a := range Agents() {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

// ── 工具函数 ───────────────────────────────────────────────────────────

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// existingOrFirst 返回第一个已存在的候选路径，全都不存在时返回第一个。
func existingOrFirst(home string, cands []string) string {
	for _, c := range cands {
		if isFile(c) {
			return c
		}
	}
	return cands[0]
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// sortedKeys 保证多键写入顺序稳定（Go map 迭代顺序随机）。
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// readOrEmpty 读 JSON/JSONC 文件；不存在返回 {}。
func readOrEmpty(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return []byte("{}"), nil
	}
	if _, err := parse(b); err != nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON/JSONC：%w", path, err)
	}
	return b, nil
}

// readOrEmptyArray 读顶层数组文件；不存在返回 []。
func readOrEmptyArray(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []byte("[]"), nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return []byte("[]"), nil
	}
	n, err := parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON：%w", path, err)
	}
	if n.kind != '[' {
		return nil, fmt.Errorf("%s 顶层不是数组（实测 WorkBuddy models.json 为顶层数组）", path)
	}
	return b, nil
}

func readOrEmptyString(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// prependUniqueString 把 v 放到 path 指向的字符串数组首位（去掉数组里已有的 v）。
// 数组不存在则创建；数组已含 v 且已在首位时原样返回。
func prependUniqueString(doc []byte, path []string, v string) ([]byte, error) {
	arr, found, err := resolve(doc, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return SetValue(doc, path, mustJSON([]string{v}))
	}
	if arr.kind != '[' {
		return nil, fmt.Errorf("agentwire: %q 不是数组", strings.Join(path, "."))
	}
	// 已是首位 → 不动（避免无谓重排用户文件，也保证重复写入幂等）。
	if len(arr.elems) > 0 {
		var first string
		if json.Unmarshal(doc[arr.elems[0].start:arr.elems[0].end], &first) == nil && first == v {
			return doc, nil
		}
	}
	// v 已在数组里但不在首位：先删掉它再前插。只动这一个元素，
	// 不整体重排——整体 MarshalIndent 会把用户原有的缩进风格冲掉。
	if prev, hit, err := RemoveStringFromArray(doc, path, v); err != nil {
		return nil, err
	} else if hit {
		doc = prev
	}
	return insertAtFront(doc, path, v)
}

// RemoveStringFromArray 从 path 指向的字符串数组里删掉等于 v 的元素。
// 返回新文档与是否真的删掉了。
func RemoveStringFromArray(doc []byte, path []string, v string) ([]byte, bool, error) {
	arr, found, err := resolve(doc, path)
	if err != nil || !found || arr.kind != '[' {
		return doc, false, err
	}
	for idx, e := range arr.elems {
		var s string
		if json.Unmarshal(doc[e.start:e.end], &s) != nil || s != v {
			continue
		}
		return cutElement(doc, arr, idx), true, nil
	}
	return doc, false, nil
}

// insertAtFront 把字符串 v 插到 path 数组的首位，其余元素与排版不动。
func insertAtFront(doc []byte, path []string, v string) ([]byte, error) {
	arr, found, err := resolve(doc, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return SetValue(doc, path, mustJSON([]string{v}))
	}
	if arr.kind != '[' || len(arr.elems) == 0 {
		return insertInto(doc, arr, mustJSON(v))
	}
	first := arr.elems[0]
	// 沿用首个元素所在行的缩进，贴合用户原有排版。
	indent := lineIndent(doc, first.start)
	compact := isSingleLine(doc[arr.start:arr.end])
	raw := mustJSON(v)
	var ins string
	if compact {
		ins = raw + ", "
	} else {
		ins = raw + ",\n" + indent
	}
	out := make([]byte, 0, len(doc)+len(ins))
	out = append(out, doc[:first.start]...)
	out = append(out, ins...)
	out = append(out, doc[first.start:]...)
	return out, nil
}
