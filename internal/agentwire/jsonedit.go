// Package agentwire 把网关的模型目录一键接到本机 AI agent 上。
//
// 两条落地路径：
//   - 片段（Snippet）：纯文本配置片段，前端复制或下载脚本，任何访问方式都可用；
//   - 写入（Apply）：直接改写 agent 自己的配置文件，只改需要的那几个键，
//     其余字节（注释、顺序、缩进）原样保留，写前留备份、可还原。
//
// 为什么不用 encoding/json 反序列化再序列化：那会把用户的配置文件整体重排，
// 注释全丢、键序变化、数字格式（1.0 / 1e3）被改写。agent 的配置文件是用户资产，
// 面板不该因为「接一个模型」就把整份文件重写一遍。参照 yetone/magpie 的做法：
// "The agent's config is rewritten atomically, and its comments, order and
// formatting stay as they were."
//
// 安全边界：写入能力只对**本机回环请求**开放（见 panel 层的 loopback 判定），
// 远程访问面板时接口一律拒绝，前端降级为片段复制。
package agentwire

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrNotFound 表示路径在文档里不存在（调用方据此决定是插入还是报错）。
var ErrNotFound = errors.New("agentwire: 路径不存在")

// span 是文档里的一段字节区间 [start, end)。
type span struct {
	start int
	end   int
}

// member 是对象的一个成员：键与值的字节区间 + 解码后的键名。
type member struct {
	key      string
	keyStart int
	keyEnd   int
	valStart int
	valEnd   int
}

// node 是解析出的一个 JSON 值：字节区间 + 容器内容（对象成员 / 数组元素）。
type node struct {
	start, end int
	kind       byte // '{' 对象、'[' 数组、'"' 字符串、'0' 数字或字面量
	members    []member
	elems      []span
}

// scanner 是 JSON / JSONC 的最小扫描器：只定位字节区间，不构造 Go 值，
// 因此注释与空白天然被保留（它们不在任何 value 的区间里）。
type scanner struct {
	b []byte
	i int
}

// skipWS 跳过空白与注释（// 行注释、/* */ 块注释）。
func (s *scanner) skipWS() error {
	for s.i < len(s.b) {
		c := s.b[s.i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			s.i++
		case c == '/' && s.i+1 < len(s.b) && s.b[s.i+1] == '/':
			for s.i < len(s.b) && s.b[s.i] != '\n' {
				s.i++
			}
		case c == '/' && s.i+1 < len(s.b) && s.b[s.i+1] == '*':
			end := indexFrom(s.b, s.i+2, "*/")
			if end < 0 {
				return fmt.Errorf("agentwire: 块注释未闭合（偏移 %d）", s.i)
			}
			s.i = end + 2
		default:
			return nil
		}
	}
	return nil
}

func indexFrom(b []byte, from int, sub string) int {
	if from > len(b) {
		return -1
	}
	i := strings.Index(string(b[from:]), sub)
	if i < 0 {
		return -1
	}
	return from + i
}

// parseString 解析一个 JSON 字符串，返回区间与解码后的内容。
func (s *scanner) parseString() (span, string, error) {
	start := s.i
	if s.i >= len(s.b) || s.b[s.i] != '"' {
		return span{}, "", fmt.Errorf("agentwire: 期望字符串（偏移 %d）", s.i)
	}
	s.i++
	for s.i < len(s.b) {
		switch s.b[s.i] {
		case '\\':
			s.i += 2
			continue
		case '"':
			s.i++
			var decoded string
			if err := json.Unmarshal(s.b[start:s.i], &decoded); err != nil {
				return span{}, "", fmt.Errorf("agentwire: 字符串解码失败（偏移 %d）：%w", start, err)
			}
			return span{start, s.i}, decoded, nil
		}
		s.i++
	}
	return span{}, "", fmt.Errorf("agentwire: 字符串未闭合（偏移 %d）", start)
}

// parseValue 解析一个值（对象 / 数组 / 字符串 / 数字 / 字面量）。
func (s *scanner) parseValue() (node, error) {
	if err := s.skipWS(); err != nil {
		return node{}, err
	}
	if s.i >= len(s.b) {
		return node{}, errors.New("agentwire: 文档意外结束")
	}
	start := s.i
	switch c := s.b[s.i]; {
	case c == '{':
		return s.parseObject(start)
	case c == '[':
		return s.parseArray(start)
	case c == '"':
		sp, _, err := s.parseString()
		if err != nil {
			return node{}, err
		}
		return node{start: sp.start, end: sp.end, kind: '"'}, nil
	default:
		for s.i < len(s.b) && !isDelim(s.b[s.i]) {
			s.i++
		}
		if s.i == start {
			return node{}, fmt.Errorf("agentwire: 无法识别的值（偏移 %d）", start)
		}
		return node{start: start, end: s.i, kind: '0'}, nil
	}
}

func isDelim(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', ',', '}', ']', '/':
		return true
	}
	return false
}

func (s *scanner) parseObject(start int) (node, error) {
	n := node{start: start, kind: '{'}
	s.i++ // 吃掉 {
	for {
		if err := s.skipWS(); err != nil {
			return node{}, err
		}
		if s.i >= len(s.b) {
			return node{}, fmt.Errorf("agentwire: 对象未闭合（偏移 %d）", start)
		}
		if s.b[s.i] == '}' {
			s.i++
			n.end = s.i
			return n, nil
		}
		if s.b[s.i] == ',' {
			s.i++ // 容忍尾逗号（JSONC）
			continue
		}
		ks, key, err := s.parseString()
		if err != nil {
			return node{}, err
		}
		if err := s.skipWS(); err != nil {
			return node{}, err
		}
		if s.i >= len(s.b) || s.b[s.i] != ':' {
			return node{}, fmt.Errorf("agentwire: 键 %q 后缺少冒号（偏移 %d）", key, s.i)
		}
		s.i++
		v, err := s.parseValue()
		if err != nil {
			return node{}, err
		}
		n.members = append(n.members, member{
			key: key, keyStart: ks.start, keyEnd: ks.end,
			valStart: v.start, valEnd: v.end,
		})
	}
}

func (s *scanner) parseArray(start int) (node, error) {
	n := node{start: start, kind: '['}
	s.i++ // 吃掉 [
	for {
		if err := s.skipWS(); err != nil {
			return node{}, err
		}
		if s.i >= len(s.b) {
			return node{}, fmt.Errorf("agentwire: 数组未闭合（偏移 %d）", start)
		}
		if s.b[s.i] == ']' {
			s.i++
			n.end = s.i
			return n, nil
		}
		if s.b[s.i] == ',' {
			s.i++
			continue
		}
		v, err := s.parseValue()
		if err != nil {
			return node{}, err
		}
		n.elems = append(n.elems, span{v.start, v.end})
	}
}

// parse 解析整份文档，返回根节点。
func parse(doc []byte) (node, error) {
	s := &scanner{b: doc}
	n, err := s.parseValue()
	if err != nil {
		return node{}, err
	}
	return n, nil
}

// child 按路径段下钻一层：对象按键名、数组按十进制下标。
func (n node) child(seg string) (node, bool, error) {
	switch n.kind {
	case '{':
		for _, m := range n.members {
			if m.key == seg {
				return node{start: m.valStart, end: m.valEnd, kind: 0}, true, nil
			}
		}
		return node{}, false, nil
	case '[':
		idx, err := strconv.Atoi(seg)
		if err != nil || idx < 0 || idx >= len(n.elems) {
			return node{}, false, nil
		}
		e := n.elems[idx]
		return node{start: e.start, end: e.end}, true, nil
	}
	return node{}, false, nil
}

// resolve 沿路径下钻，返回目标节点（重新解析子节点以拿到容器内容）。
func resolve(doc []byte, path []string) (node, bool, error) {
	if len(path) == 0 {
		n, err := parse(doc)
		return n, err == nil, err
	}
	cur, err := parse(doc)
	if err != nil {
		return node{}, false, err
	}
	for i, seg := range path {
		if cur.kind != '{' && cur.kind != '[' {
			return node{}, false, fmt.Errorf("agentwire: 路径 %q 的第 %d 段落在非容器值上", strings.Join(path, "."), i)
		}
		var found bool
		next, found, err := cur.child(seg)
		if err != nil {
			return node{}, false, err
		}
		if !found {
			return node{}, false, nil
		}
		if i == len(path)-1 {
			// 末段：容器值解析出内容并平移回绝对偏移；非容器值（字符串/数字）
			// 解析会失败，此时只需要区间本身。
			sub, err := parse(doc[next.start:next.end])
			if err != nil {
				return node{start: next.start, end: next.end}, true, nil
			}
			return shift(sub, next.start), true, nil
		}
		// 中间段：必须是容器，解析其内容继续下钻。
		sub, err := parse(doc[next.start:next.end])
		if err != nil {
			return node{}, false, fmt.Errorf("agentwire: 路径 %q 的第 %d 段不是容器", strings.Join(path, "."), i)
		}
		cur = shift(sub, next.start)
	}
	return node{}, false, nil
}

// shift 把相对区间整体平移成绝对区间。
func shift(n node, off int) node {
	n.start += off
	n.end += off
	for i := range n.members {
		n.members[i].keyStart += off
		n.members[i].keyEnd += off
		n.members[i].valStart += off
		n.members[i].valEnd += off
	}
	for i := range n.elems {
		n.elems[i].start += off
		n.elems[i].end += off
	}
	return n
}

// SetValue 把 path 处的值替换为 raw（raw 必须是合法 JSON 片段）。
// 路径不存在时插入到父对象里（父容器按需创建为对象）。
// 除目标值以外的所有字节——注释、键序、缩进——原样保留。
func SetValue(doc []byte, path []string, raw string) ([]byte, error) {
	if len(path) == 0 {
		return nil, errors.New("agentwire: 路径不能为空")
	}
	if !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("agentwire: 待写入的值不是合法 JSON：%s", raw)
	}
	target, found, err := resolve(doc, path)
	if err != nil {
		return nil, err
	}
	if found {
		out := make([]byte, 0, len(doc)+len(raw))
		out = append(out, doc[:target.start]...)
		out = append(out, raw...)
		out = append(out, doc[target.end:]...)
		return out, nil
	}
	// 逐段找最深的存在前缀，在那里插入。i 从 0 起，根容器也算合法父容器
	// （否则「文档里只有别的键、要新插一个顶层键」会走到下面的整体新建，把原文丢了）。
	for i := len(path) - 1; i >= 0; i-- {
		parent, pfound, err := resolve(doc, path[:i])
		if err != nil || !pfound {
			continue
		}
		if parent.kind != '{' && parent.kind != '[' {
			continue
		}
		// 构造待插入的成员 / 元素。
		// 缺失的是 path[i] 及其后的全部段：path[i+1:] 逐层包成嵌套值，
		// path[i] 本身是「这一层的名字」——对象父容器要写成 `"名": 值` 的成员，
		// 数组父容器则是按 path[i] 当下标追加元素。
		inner := raw
		for j := len(path) - 1; j > i; j-- {
			inner = "{" + strconv.Quote(path[j]) + ":" + inner + "}"
		}
		var piece string
		if parent.kind == '{' {
			piece = strconv.Quote(path[i]) + ": " + inner
		} else {
			piece = inner
		}
		return insertInto(doc, parent, piece)
	}
	// 文档不是容器（空文件 / 非 JSON）：整体新建。
	return []byte("{\n" + indentOf(doc) + strconv.Quote(path[0]) + ": " + raw + "\n}\n"), nil
}

// insertInto 把 raw 作为新成员/新元素追加到容器 n 的末尾。
//
// 锚点必须是「容器的闭合括号之前」，而不是最后一个成员的值末尾：
// JSON 允许成员与闭合括号之间有空白和注释（`{"a":1 /* c */ }`），
// 锚在值末尾会把逗号插进注释里，产出非法 JSON。
func insertInto(doc []byte, n node, raw string) ([]byte, error) {
	open := doc[n.start]
	closeCh := byte('}')
	if open == '[' {
		closeCh = ']'
	}
	closer := n.end - 1
	for closer > n.start && doc[closer] != closeCh {
		closer--
	}
	if closer <= n.start {
		return nil, errors.New("agentwire: 容器未闭合")
	}
	// 空容器：注释原样保留，新内容插在其后。
	if (n.kind == '{' && len(n.members) == 0) || (n.kind == '[' && len(n.elems) == 0) {
		return insertIntoEmpty(doc, n, raw)
	}
	var childIndent string
	switch n.kind {
	case '{':
		childIndent = lineIndent(doc, n.members[len(n.members)-1].keyStart)
	case '[':
		childIndent = lineIndent(doc, n.elems[len(n.elems)-1].start)
	default:
		return nil, errors.New("agentwire: 只能向对象或数组追加")
	}
	compact := isSingleLine(doc[n.start:n.end])
	if compact {
		// 单行容器保持单行：直接插在闭合括号前。
		ins := ", " + raw
		out := make([]byte, 0, len(doc)+len(ins))
		out = append(out, doc[:closer]...)
		out = append(out, ins...)
		out = append(out, doc[closer:]...)
		return out, nil
	}
	// 多行：注释原样留在前面，新内容另起一行。
	// raw 自身含换行时（多行对象），后续行需要按 child 缩进，否则
	// 闭合括号会与成员同级——语法上合法但很难读，且容易与后续编辑错位。
	inner := string(doc[n.start+1 : closer])
	trimmed := strings.TrimRight(inner, " \t\r\n")
	if strings.Contains(raw, "\n") {
		raw = reindent(raw, childIndent)
	}
	ins := "," + "\n" + childIndent + raw + "\n" + lineIndent(doc, n.start)
	out := make([]byte, 0, len(doc)+len(ins))
	out = append(out, doc[:n.start+1]...)
	out = append(out, trimmed...)
	out = append(out, ins...)
	out = append(out, doc[closer:]...)
	return out, nil
}

// reindent 给 raw 的第 2 行起每行加 prefix 缩进（首行由调用方负责）。
func reindent(raw, prefix string) string {
	lines := strings.Split(raw, "\n")
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

// insertIntoEmpty 处理空容器：保留内部注释，把新内容插在注释之后。
func insertIntoEmpty(doc []byte, n node, raw string) ([]byte, error) {
	open := doc[n.start]
	closeCh := byte('}')
	if open == '[' {
		closeCh = ']'
	}
	// 定位右括号（跳过尾部注释）。
	closer := n.end - 1
	for closer > n.start && doc[closer] != closeCh {
		closer--
	}
	if closer <= n.start {
		return nil, errors.New("agentwire: 容器未闭合")
	}
	inner := doc[n.start+1 : closer]
	base := lineIndent(doc, n.start)
	child := base + "  "
	if isSingleLine(doc[n.start:n.end]) {
		// 单行空容器 → 保持单行风格。
		out := make([]byte, 0, len(doc)+len(raw))
		out = append(out, doc[:n.start+1]...)
		out = append(out, raw...)
		out = append(out, doc[closer:]...)
		return out, nil
	}
	// 多行：注释原样留在前面，新内容另起一行。
	trimmed := strings.TrimRight(string(inner), " \t\r\n")
	if strings.Contains(raw, "\n") {
		raw = reindent(raw, child)
	}
	ins := "\n" + child + raw + "\n" + base
	out := make([]byte, 0, len(doc)+len(ins))
	out = append(out, doc[:n.start+1]...)
	out = append(out, trimmed...)
	out = append(out, ins...)
	out = append(out, doc[closer:]...)
	return out, nil
}

// UpsertArrayObject 在 path 指向的数组里，按 keyField == keyValue 定位元素：
// 命中则整元素替换为 raw，未命中则追加。数组不存在时创建。
// 空 path 表示文档根（WorkBuddy 的 models.json 就是顶层数组）。
func UpsertArrayObject(doc []byte, path []string, keyField, keyValue, raw string) ([]byte, error) {
	if !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("agentwire: 待写入的元素不是合法 JSON：%s", raw)
	}
	arr, found, err := resolve(doc, path)
	if err != nil {
		return nil, err
	}
	if !found {
		if len(path) == 0 {
			return []byte("[" + raw + "]"), nil
		}
		return SetValue(doc, path, "["+raw+"]")
	}
	if arr.kind != '[' {
		return nil, fmt.Errorf("agentwire: %q 不是数组", strings.Join(path, "."))
	}
	for _, e := range arr.elems {
		// parse 作用于切片，成员区间是相对偏移，必须平移回绝对偏移再切文档。
		elem, err := parse(doc[e.start:e.end])
		if err != nil || elem.kind != '{' {
			continue
		}
		elem = shift(elem, e.start)
		hit := false
		for _, m := range elem.members {
			if m.key != keyField {
				continue
			}
			var v string
			if json.Unmarshal(doc[m.valStart:m.valEnd], &v) == nil && v == keyValue {
				hit = true
			}
			break
		}
		if hit {
			// 替换已有元素：缩进要贴合该元素当前所在行，否则第二次写入
			// 会比第一次多一层缩进，导致写入不幂等。
			replaced := raw
			if strings.Contains(raw, "\n") && !isSingleLine(doc[e.start:e.end]) {
				replaced = reindent(raw, lineIndent(doc, e.start))
			}
			out := make([]byte, 0, len(doc)+len(replaced))
			out = append(out, doc[:e.start]...)
			out = append(out, replaced...)
			out = append(out, doc[e.end:]...)
			return out, nil
		}
	}
	return insertInto(doc, arr, raw)
}

// RemoveArrayObject 从 path 数组里删除 keyField == keyValue 的元素。
// 返回新文档与是否真的删掉了。
func RemoveArrayObject(doc []byte, path []string, keyField, keyValue string) ([]byte, bool, error) {
	arr, found, err := resolve(doc, path)
	if err != nil || !found || arr.kind != '[' {
		return doc, false, err
	}
	for idx, e := range arr.elems {
		// 同上：parse 结果是相对偏移，需平移回绝对偏移。
		elem, err := parse(doc[e.start:e.end])
		if err != nil || elem.kind != '{' {
			continue
		}
		elem = shift(elem, e.start)
		for _, m := range elem.members {
			if m.key != keyField {
				continue
			}
			var v string
			if json.Unmarshal(doc[m.valStart:m.valEnd], &v) != nil || v != keyValue {
				break
			}
			return cutElement(doc, arr, idx), true, nil
		}
	}
	return doc, false, nil
}

// cutElement 删除数组第 idx 个元素，连带它前面的逗号与所在行的缩进。
func cutElement(doc []byte, arr node, idx int) []byte {
	e := arr.elems[idx]
	from, to := e.start, e.end
	if idx > 0 {
		// 连同前一个逗号一起删（保留前一个元素结尾后的空白直到逗号）。
		prevEnd := arr.elems[idx-1].end
		i := prevEnd
		for i < from && (doc[i] == ' ' || doc[i] == '\t' || doc[i] == '\n' || doc[i] == '\r') {
			i++
		}
		if i < from && doc[i] == ',' {
			from = i
		}
	} else if idx+1 < len(arr.elems) {
		// 首元素：连带后面的逗号一起删。
		next := arr.elems[idx+1].start
		i := to
		for i < next && (doc[i] == ' ' || doc[i] == '\t' || doc[i] == '\n' || doc[i] == '\r') {
			i++
		}
		if i < next && doc[i] == ',' {
			to = i + 1
		}
	}
	// 顺带清掉该元素所在行的行首缩进，避免留空行。
	for from > 0 && (doc[from-1] == ' ' || doc[from-1] == '\t') {
		from--
	}
	if from > 0 && doc[from-1] == '\n' {
		from--
	}
	out := make([]byte, 0, len(doc))
	out = append(out, doc[:from]...)
	out = append(out, doc[to:]...)
	return out
}

// lineIndent 返回 off 所在行的行首缩进。
func lineIndent(doc []byte, off int) string {
	if off > len(doc) {
		off = len(doc)
	}
	ls := 0
	for i := off - 1; i >= 0; i-- {
		if doc[i] == '\n' {
			ls = i + 1
			break
		}
	}
	i := ls
	for i < len(doc) && (doc[i] == ' ' || doc[i] == '\t') {
		i++
	}
	return string(doc[ls:i])
}

// indentOf 探测文档缩进风格（默认两个空格）。
func indentOf(doc []byte) string {
	if i := strings.Index(string(doc), "\n"); i >= 0 {
		j := i + 1
		for j < len(doc) && (doc[j] == ' ' || doc[j] == '\t') {
			j++
		}
		if j > i+1 {
			return string(doc[i+1 : j])
		}
	}
	return "  "
}

// isSingleLine 判断片段是否不含换行（用于决定追加时用紧凑还是多行风格）。
func isSingleLine(b []byte) bool { return strings.IndexByte(string(b), '\n') < 0 }
