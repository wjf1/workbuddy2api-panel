package panel

import (
	"regexp"
	"strings"
	"testing"
)

// 「一键接入 Agent」前端结构的钉子测试。
//
// 为什么需要：接入弹窗是本轮新增的用户可见交互，依赖一批新 id 与
// app.js 里的处理函数。id 重名或函数名漂移都会让按钮点了没反应，
// 而这类故障在纯后端测试里完全不可见（LESSONS：id 重名让自动化断言全绿假阳性）。

// TestAgentWireIDsPresentAndUnique 弹窗用到的 id 必须都在 index.html 里，
// 且各自只出现一次（重名会让 getElementById 恒取文档顺序第一个）。
func TestAgentWireIDsPresentAndUnique(t *testing.T) {
	ids := []string{
		"awVeil", "awAgent", "awModel", "awEffort", "awNote", "awModelList",
		"awSnippet", "awPreviewNote", "awFiles", "awBackupsNote", "awBackups", "awErr",
		"btnAwOpen", "btnAwCopy", "btnAwPreview", "btnAwApply", "btnAwRestore", "btnAwClose",
	}
	html := string(indexHTML)
	for _, id := range ids {
		n := len(regexp.MustCompile(`\bid="`+regexp.QuoteMeta(id)+`"`).FindAllString(html, -1))
		if n != 1 {
			t.Errorf("id=%q 在 index.html 里出现 %d 次（应为 1）", id, n)
		}
	}
}

// TestAgentWireHandlersWired app.js 里必须存在对应的处理函数与绑定，
// 且事件绑定走 addEventListener / onclick 赋值，不是内联属性。
func TestAgentWireHandlersWired(t *testing.T) {
	js := string(appJS)
	for _, fn := range []string{
		"function openAgentWire", "function awBody", "function awRenderAgents",
		"function awRenderModels", "function awLoadSnippet", "function awRenderPlan",
		"function awLoadBackups", "function awDiffLines",
	} {
		if !strings.Contains(js, fn) {
			t.Errorf("app.js 缺少 %s", fn)
		}
	}
	for _, bind := range []string{
		"$('btnAwOpen').onclick", "$('btnAwClose').onclick",
		"$('btnAwCopy').onclick", "$('btnAwPreview').onclick",
		"$('btnAwApply').onclick", "$('btnAwRestore').onclick",
		"$('awAgent').onchange", "$('awModel').onchange", "$('awEffort').onchange",
	} {
		if !strings.Contains(js, bind) {
			t.Errorf("app.js 缺少绑定 %s", bind)
		}
	}
}

// TestAgentWireUsesNoInnerHTML 新代码必须走 mk()，不得新增 innerHTML
// （棘轮测试只锁总量，这里再钉一次新增部分，便于 review 时定位）。
func TestAgentWireUsesNoInnerHTML(t *testing.T) {
	js := string(appJS)
	idx := strings.Index(js, "一键接入 Agent")
	if idx < 0 {
		t.Fatal("app.js 里找不到「一键接入 Agent」段")
	}
	tail := js[idx:]
	if strings.Contains(tail, "innerHTML") {
		t.Error("「一键接入 Agent」段不应使用 innerHTML（用 mk()）")
	}
}

// TestAgentWireSnippetIsTextContent 片段是服务端数据，必须走 textContent，
// 不能拼进 HTML（片段里含 api_key，且模型名来自上游）。
func TestAgentWireSnippetIsTextContent(t *testing.T) {
	js := string(appJS)
	if !strings.Contains(js, "$('awSnippet').textContent = awLastSnippet") {
		t.Error("片段必须用 textContent 渲染")
	}
}

// TestAgentWireDisablesWriteWhenRemote 远程访问时必须隐藏/禁用写入按钮，
// 并给出说明——降级提示是这个功能的安全契约的一部分。
func TestAgentWireDisablesWriteWhenRemote(t *testing.T) {
	js := string(appJS)
	for _, want := range []string{
		"awCanWrite",
		"$('btnAwApply').hidden = !awCanWrite",
		"当前为远程访问",
		"当前为本机访问",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js 缺少降级逻辑片段：%s", want)
		}
	}
}

// TestAgentWireEntryButtonInModelsView 入口按钮必须在「模型能力」视图里，
// 而不是别的视图（祖先链校验，避免挂到错误容器后"元素在但不显示"）。
func TestAgentWireEntryButtonInModelsView(t *testing.T) {
	html := string(indexHTML)
	start := strings.Index(html, `id="view-models"`)
	if start < 0 {
		t.Fatal("找不到 view-models")
	}
	// 取该 section 到下一个 section 之前。
	rest := html[start:]
	if end := strings.Index(rest, `<section class="view"`); end > 0 {
		rest = rest[:end]
	}
	if !strings.Contains(rest, `id="btnAwOpen"`) {
		t.Error("btnAwOpen 必须在 view-models 视图内")
	}
}
