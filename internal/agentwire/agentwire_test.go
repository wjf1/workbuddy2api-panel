package agentwire

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetValueKeepsCommentsAndOrder 是本包的核心承诺：只改目标值，
// 其余字节（注释、键序、缩进）原样保留。
func TestSetValueKeepsCommentsAndOrder(t *testing.T) {
	doc := []byte(`{
  // 顶层注释必须留着
  "alpha": 1,
  "env": {
    "A": "1",   // 行尾注释
    "B": "2"
  },
  "zeta": [1, 2, 3]
}
`)
	out, err := SetValue(doc, []string{"env", "A"}, `"changed"`)
	if err != nil {
		t.Fatalf("SetValue: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"// 顶层注释必须留着",
		"// 行尾注释",
		`"zeta": [1, 2, 3]`,
		`"B": "2"`,
		`"A": "changed"`,
		`"alpha": 1`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("输出丢失了 %q\n---\n%s", want, s)
		}
	}
	// 键序不变：alpha 仍在 env 之前。
	if strings.Index(s, `"alpha"`) > strings.Index(s, `"env"`) {
		t.Errorf("键序被重排：\n%s", s)
	}
	// 仍然能被本包的解析器完整解析（JSONC 容错），且顶层成员数不变。
	n, err := parse(out)
	if err != nil {
		t.Fatalf("输出无法解析：%v\n%s", err, s)
	}
	if len(n.members) != 3 {
		t.Errorf("顶层成员数变了：%d\n%s", len(n.members), s)
	}
}

// TestSetValueInsertsMissingNestedPath 验证路径缺失时逐层建对象，且不破坏原文。
func TestSetValueInsertsMissingNestedPath(t *testing.T) {
	doc := []byte(`{
  "keep": true
}
`)
	out, err := SetValue(doc, []string{"a", "b", "c"}, `42`)
	if err != nil {
		t.Fatalf("SetValue: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("输出不是合法 JSON：%v\n%s", err, out)
	}
	if got["keep"] != true {
		t.Errorf("原有键被丢了：%s", out)
	}
	a, _ := got["a"].(map[string]any)
	b, _ := a["b"].(map[string]any)
	if b["c"] != float64(42) {
		t.Errorf("嵌套写入不对：%s", out)
	}
}

// TestSetValueIntoEmptyObject 空容器也要能插。
func TestSetValueIntoEmptyObject(t *testing.T) {
	doc := []byte(`{
  "provider": {}
}
`)
	out, err := SetValue(doc, []string{"provider", "wb2api"}, `{"type":"x"}`)
	if err != nil {
		t.Fatalf("SetValue: %v", err)
	}
	var got map[string]map[string]map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("输出不是合法 JSON：%v\n%s", err, out)
	}
	if got["provider"]["wb2api"]["type"] != "x" {
		t.Errorf("空对象插入不对：%s", out)
	}
}

// TestSetValueRejectsBadJSON 待写入的值必须是合法 JSON。
func TestSetValueRejectsBadJSON(t *testing.T) {
	if _, err := SetValue([]byte(`{}`), []string{"a"}, `{bad`); err == nil {
		t.Fatal("应当拒绝非法 JSON 值")
	}
}

// TestSetValueTrailingCommaAndJSONC 容忍 JSONC 的尾逗号与块注释。
func TestSetValueTrailingCommaAndJSONC(t *testing.T) {
	doc := []byte(`{
  /* 块注释 */
  "a": 1,
}
`)
	out, err := SetValue(doc, []string{"a"}, `2`)
	if err != nil {
		t.Fatalf("SetValue: %v", err)
	}
	if !strings.Contains(string(out), `"a": 2`) {
		t.Errorf("替换失败：%s", out)
	}
	if !strings.Contains(string(out), "块注释") {
		t.Errorf("块注释丢了：%s", out)
	}
}

// TestUpsertArrayObjectReplacesAndAppends 数组按 keyField upsert：
// 命中替换、未命中追加、其余元素不动。
func TestUpsertArrayObjectReplacesAndAppends(t *testing.T) {
	doc := []byte(`{
  "rules": [
    {"id": "a", "v": 1},
    {"id": "b", "v": 2}
  ]
}
`)
	out, err := UpsertArrayObject(doc, []string{"rules"}, "id", "a", `{"id":"a","v":99}`)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var got struct {
		Rules []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, out)
	}
	if len(got.Rules) != 2 || got.Rules[0]["v"] != float64(99) || got.Rules[1]["v"] != float64(2) {
		t.Errorf("替换不对：%s", out)
	}

	out2, err := UpsertArrayObject(doc, []string{"rules"}, "id", "c", `{"id":"c","v":3}`)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := json.Unmarshal(out2, &got); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, out2)
	}
	if len(got.Rules) != 3 || got.Rules[2]["id"] != "c" {
		t.Errorf("追加不对：%s", out2)
	}
}

// TestUpsertArrayObjectRootLevel 顶层数组（WorkBuddy models.json 的形态）。
func TestUpsertArrayObjectRootLevel(t *testing.T) {
	doc := []byte(`[{"id":"x","name":"X"}]`)
	out, err := UpsertArrayObject(doc, []string{}, "id", "y", `{"id":"y","name":"Y"}`)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, out)
	}
	if len(got) != 2 || got[1]["id"] != "y" {
		t.Errorf("顶层数组追加不对：%s", out)
	}
}

// TestRemoveArrayObject 删除元素后仍是合法 JSON 且其余元素不动。
func TestRemoveArrayObject(t *testing.T) {
	doc := []byte(`{
  "rules": [
    {"id": "a"},
    {"id": "b"},
    {"id": "c"}
  ]
}
`)
	out, ok, err := RemoveArrayObject(doc, []string{"rules"}, "id", "b")
	if err != nil || !ok {
		t.Fatalf("remove: ok=%v err=%v", ok, err)
	}
	var got struct {
		Rules []map[string]string `json:"rules"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, out)
	}
	if len(got.Rules) != 2 || got.Rules[0]["id"] != "a" || got.Rules[1]["id"] != "c" {
		t.Errorf("删除不对：%s", out)
	}
}

// TestTOMLSetPreservesComments Codex 的 config.toml 改动必须保住注释与其它节。
func TestTOMLSetPreservesComments(t *testing.T) {
	doc := `# 顶部注释
model = "old"          # 行尾注释
notify = ["x"]

[desktop]
localeOverride = "zh-CN"

[model_providers.other]
base_url = "http://other"
`
	out, err := TOMLSet(doc, "", "model", `"new"`)
	if err != nil {
		t.Fatalf("TOMLSet: %v", err)
	}
	s := out
	for _, want := range []string{
		"# 顶部注释", "# 行尾注释", `model = "new"`,
		"[desktop]", `localeOverride = "zh-CN"`, "[model_providers.other]",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("输出丢失 %q\n---\n%s", want, s)
		}
	}
	// 新增节与键。
	out2, err := TOMLSet(out, "model_providers.wb2api", "base_url", `"http://127.0.0.1:7863/v1"`)
	if err != nil {
		t.Fatalf("TOMLSet 新增节: %v", err)
	}
	if !strings.Contains(out2, "[model_providers.wb2api]") ||
		!strings.Contains(out2, `base_url = "http://127.0.0.1:7863/v1"`) {
		t.Errorf("新增节失败：\n%s", out2)
	}
	if !strings.Contains(out2, "[model_providers.other]") {
		t.Errorf("原有节丢了：\n%s", out2)
	}
}

// TestTOMLGetAndUnquote 读回值。
func TestTOMLGetAndUnquote(t *testing.T) {
	doc := "model = \"cn:glm-5.2\"  # c\n"
	v, ok := TOMLGet(doc, "", "model")
	if !ok {
		t.Fatal("应当读到 model")
	}
	if got := TOMLUnquote(v); got != "cn:glm-5.2" {
		t.Errorf("TOMLUnquote = %q", got)
	}
}

// TestAgentsRenderAgainstRealFiles 用本机真实配置形态做夹具，
// 验证五个 adapter 都能产出合法内容且不破坏既有键。
func TestAgentsRenderAgainstRealFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	in := Input{
		BaseURL: "http://127.0.0.1:7863",
		APIKey:  "test-key",
		Model:   "cn:glm-5.2",
		Models: []Model{
			{ID: "cn:glm-5.2", Name: "GLM-5.2", Vendor: "Zhipu", SupportsToolCall: true, SupportsImages: true,
				SupportsReasoning: true, Efforts: []string{"low", "high"}, MaxInputTokens: 200000, MaxOutputTokens: 32000},
			{ID: "global:gpt-5.4", Name: "GPT-5.4", Vendor: "OpenAI", MaxInputTokens: 400000},
		},
		Effort: "high",
	}

	// 预置真实形态的配置文件。
	mustWrite(t, filepath.Join(home, ".claude", "settings.json"), `{
  "env": {"EXISTING": "keep-me"},
  "permissions": {"allow": ["Bash"]}
}
`)
	mustWrite(t, filepath.Join(home, ".codex", "config.toml"), `# my codex
model = "old"
[desktop]
localeOverride = "zh-CN"
`)
	mustWrite(t, filepath.Join(home, ".zcode", "v2", "provider_config.json"), `{
  "schemaVersion": 1,
  "config": {
    "providerOrder": ["commandcode"],
    "providerConfigRules": {
      "providerRules": [
        {"providerId": "commandcode", "providerName": "cc", "config": {}}
      ]
    }
  }
}
`)
	mustWrite(t, filepath.Join(home, ".config", "opencode", "opencode.jsonc"), `{
  // opencode 配置
  "$schema": "https://opencode.ai/config.json"
}
`)
	mustWrite(t, filepath.Join(home, ".workbuddy", "models.json"), `[
  {"id": "old-model", "name": "Old", "url": "http://x/v1/chat/completions", "apiKey": "k"}
]
`)

	for _, a := range Agents() {
		t.Run(a.ID, func(t *testing.T) {
			if !a.Detect(home) {
				t.Errorf("Detect 未识别到已预置的 %s", a.ID)
			}
			rendered, err := a.Render(home, in)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if len(rendered) == 0 {
				t.Fatal("Render 没有产出任何文件")
			}
			for path, content := range rendered {
				switch {
				case strings.HasSuffix(path, ".toml"):
					if !strings.Contains(content, "cn:glm-5.2") {
						t.Errorf("%s 里没有所选模型：\n%s", path, content)
					}
				case strings.HasSuffix(path, ".json") || strings.HasSuffix(path, ".jsonc"):
					// 必须能被本包的 JSON/JSONC 解析器完整解析。
					if _, err := parse([]byte(content)); err != nil {
						t.Errorf("%s 不是合法的 JSON/JSONC：%v\n%s", path, err, content)
					}
				default:
					t.Errorf("意外的文件类型：%s", path)
				}
			}
			// 片段也要能生成且含关键信息。
			sn := a.Snippet(in)
			if !strings.Contains(sn, "7863") || !strings.Contains(sn, "cn:glm-5.2") {
				t.Errorf("片段缺少网关地址或模型：\n%s", sn)
			}
		})
	}

	// 幂等：第二次 Render 不应再增加条目。
	zr, ok := Lookup("zcode")
	if !ok {
		t.Fatal("Lookup zcode 失败")
	}
	pz := filepath.Join(home, ".zcode", "v2", "provider_config.json")
	first, err := zr.Render(home, in)
	if err != nil {
		t.Fatalf("zcode 首次 Render: %v", err)
	}
	if err := os.WriteFile(pz, []byte(first[pz]), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := zr.Render(home, in)
	if err != nil {
		t.Fatalf("zcode 二次 Render: %v", err)
	}
	if first[pz] != second[pz] {
		t.Errorf("zcode 写入不幂等：\n--- 第一次\n%s\n--- 第二次\n%s", first[pz], second[pz])
	}
}

// TestWorkBuddyKeepsExistingModels WorkBuddy 的数组里原有条目不能丢。
func TestWorkBuddyKeepsExistingModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".workbuddy", "models.json")
	mustWrite(t, path, `[
  {"id": "old-model", "name": "Old", "url": "http://x/v1/chat/completions", "apiKey": "k"}
]
`)
	a, _ := Lookup("workbuddy")
	out, err := a.Render(home, Input{
		BaseURL: "http://127.0.0.1:7863", APIKey: "k", Model: "cn:glm-5.2",
		Models: []Model{{ID: "cn:glm-5.2", Name: "GLM-5.2"}},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(out[path]), &list); err != nil {
		t.Fatalf("不是合法 JSON：%v\n%s", err, out[path])
	}
	found := false
	for _, m := range list {
		if m["id"] == "old-model" {
			found = true
		}
	}
	if !found {
		t.Errorf("原有模型丢了：%s", out[path])
	}
	// url 必须是完整端点，不是 /v1 根。
	for _, m := range list {
		if m["id"] == "cn:glm-5.2" {
			if u, _ := m["url"].(string); u != "http://127.0.0.1:7863/v1/chat/completions" {
				t.Errorf("WorkBuddy url 必须是完整端点，实际 %q", u)
			}
		}
	}
}

// TestApplyWritesAndRestores 走完整落盘 + 备份 + 还原链路。
func TestApplyWritesAndRestores(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".codex", "config.toml")
	orig := "# mine\nmodel = \"old\"\n"
	mustWrite(t, path, orig)

	in := Input{BaseURL: "http://127.0.0.1:7863", APIKey: "k", Model: "cn:glm-5.2"}
	plan, err := BuildPlan("codex", in)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(plan.Files) != 1 || !plan.Files[0].Changed {
		t.Fatalf("预览应显示有改动：%+v", plan.Files)
	}
	if plan.Files[0].Before != orig {
		t.Errorf("预览的 Before 应是原文")
	}
	// BuildPlan 不落盘。
	if got := readFile(t, path); got != orig {
		t.Errorf("BuildPlan 不应写盘，实际：%s", got)
	}

	if _, err := Apply("codex", in); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	after := readFile(t, path)
	if !strings.Contains(after, "cn:glm-5.2") {
		t.Errorf("写入后没有新模型：\n%s", after)
	}
	if !strings.Contains(after, "# mine") {
		t.Errorf("写入丢了注释：\n%s", after)
	}

	bs, err := ListBackups("codex")
	if err != nil {
		t.Fatalf("ListBackups: %v", err)
	}
	if len(bs) == 0 {
		t.Fatal("应当留有备份")
	}
	if err := Restore("codex", bs[0].Path); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := readFile(t, path); got != orig {
		t.Errorf("还原后应回到原文，实际：\n%s", got)
	}
}

// TestRestoreRejectsForeignPath 还原只接受该 agent 自己的备份，拒绝任意外部路径。
func TestRestoreRejectsForeignPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(t.TempDir(), "evil.toml.wb2api-20260101-000000.bak")
	mustWrite(t, outside, "model = \"evil\"\n")
	if err := Restore("codex", outside); err == nil {
		t.Fatal("应当拒绝不属于该 agent 的备份路径")
	}
}

// TestInputValidate 缺参数时报面向用户的错误。
func TestInputValidate(t *testing.T) {
	if err := (Input{BaseURL: "http://x"}).validate(); err == nil {
		t.Error("缺 model 应报错")
	}
	if err := (Input{Model: "cn:a"}).validate(); err == nil {
		t.Error("缺 baseURL 应报错")
	}
	if err := (Input{BaseURL: "http://x", Model: "cn:a"}).validate(); err != nil {
		t.Errorf("完整输入不应报错：%v", err)
	}
}

// TestKeyFallback 网关未启用鉴权时不能写空 apiKey（多数 agent 会当成未配置）。
func TestKeyFallback(t *testing.T) {
	if got := (Input{APIKey: ""}).key(); got == "" {
		t.Error("空 api_key 应回落占位符，而非空串")
	}
	if got := (Input{APIKey: "real"}).key(); got != "real" {
		t.Errorf("有 api_key 时应原样返回，实际 %q", got)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
