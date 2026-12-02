package panel

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// innerHTMLBaseline 是 app.js 里 innerHTML 赋值的数量上限（棘轮）。
//
// 为什么是棘轮而不是清零：app.js 既有 79 处 innerHTML 字符串拼接，承载着焦点快照
// 恢复、a11y 属性、SVG 图标等逻辑，全量改写成 DOM API 是 4600 行文件的重写——
// 投入大、回归风险高、且 magpie 自己也保留 7 处 innerHTML 用于 SVG 常量。
// 已逐行核过：42 行含服务端可控字段的拼接全部经 esc()（TestAppJSServerFieldsEscaped
// 把这条规则钉死）。所以现有 innerHTML 在 XSS 上是干净的；风险只在「每处都要记得
// esc()」的评审负担。棘轮让这个负担只减不增：新代码一律用 mk() 工厂（textContent
// 路径，结构上不可能变成 HTML）。
//
// 要下调这个数字：把若干处 innerHTML 改成 mk()，跑一次本测试按实际数字更新基线。
// 要上调：先问自己为什么不用 mk()。
const innerHTMLBaseline = 79

// TestAppJSInnerHTMLRatchet 钉死 app.js 的 innerHTML 赋值数不超过基线。
func TestAppJSInnerHTMLRatchet(t *testing.T) {
	src, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	n := strings.Count(string(src), ".innerHTML")
	if n > innerHTMLBaseline {
		t.Errorf("app.js 的 innerHTML 赋值数为 %d，超过基线 %d；新代码请用 mk() 工厂（见 app.js 顶部注释），不要新增 innerHTML 拼接", n, innerHTMLBaseline)
	}
	if n < innerHTMLBaseline {
		t.Logf("app.js 的 innerHTML 赋值数降到 %d（基线 %d），请把 innerHTMLBaseline 下调到 %d 以锁住成果", n, innerHTMLBaseline, n)
	}
}

// serverFieldRe 匹配服务端可控的字符串字段的访问。
//
// 这些字段的值来自上游 / 用户输入 / 其它客户端，是可以携带 HTML 的：
// nickname、禁用原因、模型名、请求路径、错误文案、客户端 UA/IP、标签等。
// 数字字段（credits / remain / size）与布尔字段不在此列——它们拼进 HTML 无害。
var serverFieldRe = regexp.MustCompile(`\.\b(nickname|reason|disabled_reason|model|title|detail|ua|user_agent|client_ip|path|outcome|error|message|label|name|pkg|member_pkg|tag|key|account|version|latest|note|msg|uid)\b`)

// htmlLineRe 判断一行是否在拼 HTML（含标签或 innerHTML 上下文）。
var htmlLineRe = regexp.MustCompile(`<[/!a-zA-Z]|\.innerHTML|insertAdjacentHTML`)

// TestAppJSServerFieldsEscaped 钉死：拼 HTML 的行里，服务端可控字段必须经 esc()。
//
// 两条放行规则（与实际代码一致）：
//   - 字段紧跟在 esc( / sanitizeAccReason( 之后；
//   - 字段被拼进一个**局部变量**，该变量随后整体经 esc() 进 HTML（如 credTip 含
//     c.model，但 579 行是 esc(credTip)）——这种"外层统一转义"靠人工核过，
//     本测试用变量名白名单放行，新增此类变量要同时加进 whiteList 并核过外层。
//
// 为什么精确到字段而不是扫所有插值：启发式扫所有 `'+' expr` 会命中 223 处，绝大多数
// 是数字 / CSS 类名 / 已拼好的 HTML 片段，噪声淹没了真信号。
func TestAppJSServerFieldsEscaped(t *testing.T) {
	src, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	// 外层统一转义的局部变量白名单（核过：拼进 HTML 前整体 esc()）。
	whiteList := map[string]bool{
		"credTip": true, "usageTitle": true, "rowLabel": true, "sdTip": true,
		"limTip": true, "reason": true, "tip": true,
	}
	for i, line := range strings.Split(string(src), "\n") {
		if !htmlLineRe.MatchString(line) || strings.Contains(line, "esc(") && !hasUnescapedServerField(line, whiteList) {
			continue
		}
		if hasUnescapedServerField(line, whiteList) {
			t.Errorf("app.js:%d 服务端字段未经 esc() 直接拼进 HTML:\n  %s", i+1, strings.TrimSpace(line))
		}
	}
}

// hasUnescapedServerField 判断该行是否存在「服务端字段访问，且不在 esc()/sanitizeAccReason() 调用内、也不是白名单变量的赋值行」。
//
// 放行规则（与实际代码一致，逐条核过）：
//   - 字段在该行**任意位置**被 esc()/sanitizeAccReason() 包过即放行——同一变量既做条件
//     又做输出是常见模式（`s.nickname ? esc(s.nickname) : '未命名'`），做条件的那次
//     不进 HTML；
//   - 字段是 colorOf()/fmtTok() 等格式化函数的入参——这些函数返回的是 CSS 颜色 /
//     格式化数字，不含原始字符串；
//   - 是白名单变量的赋值行（const credTip = ... c.model ...，外层随后整体 esc）。
func hasUnescapedServerField(line string, whiteList map[string]bool) bool {
	// 该行被 esc()/sanitizeAccReason()/格式化函数包住的所有字段名——同一字段在
	// 条件位置（`s.nickname ?`、`if (acc.reason)`、`t.title || ...`）再出现时放行。
	escaped := map[string]bool{}
	for _, fn := range []string{"esc(", "sanitizeAccReason(", "colorOf(", "fmtTok(", "fmtK(", "fmtCredit(", "fmtModelRate(", "fmtLocalDateTime(", "parseAPITime(", "ago("} {
		for _, arg := range callArgs(line, fn) {
			for _, f := range serverFieldRe.FindAllString(arg, -1) {
				escaped[f] = true
			}
		}
	}
	if assigned := varAssignedIn(line); assigned != "" && whiteList[assigned] {
		return false
	}
	rest := line
	for _, fn := range []string{"esc(", "sanitizeAccReason(", "colorOf(", "fmtTok(", "fmtK(", "fmtCredit(", "fmtModelRate(", "fmtLocalDateTime(", "parseAPITime(", "ago("} {
		rest = stripCalls(rest, fn)
	}
	for _, f := range serverFieldRe.FindAllString(rest, -1) {
		if !escaped[f] {
			return true
		}
	}
	return false
}

// callArgs 返回 text 里所有 name( 开头、括号配平的调用的实参文本（不含括号）。
func callArgs(text, name string) []string {
	var out []string
	for {
		i := strings.Index(text, name)
		if i < 0 {
			return out
		}
		text = text[i+len(name):]
		depth := 1
		j := 0
		for ; j < len(text) && depth > 0; j++ {
			switch text[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		out = append(out, text[:j-1])
		text = text[j:]
	}
}

// stripCalls 把 text 里所有 name( 开头、括号配平的调用整体剥掉（含嵌套），返回剩余文本。
// 不处理字符串字面量里的括号——本用途下字段不会出现在字符串字面量里，够用。
func stripCalls(text, name string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, name)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		text = text[i+len(name):]
		depth := 1
		j := 0
		for ; j < len(text) && depth > 0; j++ {
			switch text[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		text = text[j:]
	}
}

// varAssignedIn 提取一行里 const/let/var 声明的变量名（无则空串）。
var varAssignRe = regexp.MustCompile(`^\s*(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=`)

func varAssignedIn(line string) string {
	if m := varAssignRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}
