package agentwire

import (
	"fmt"
	"strconv"
	"strings"
)

// 本文件是 TOML 的最小「按节按键」改写器，只服务 Codex 的 ~/.codex/config.toml。
//
// 为什么不用第三方 TOML 库：本仓库运行时依赖只有 redis/go-redis/v9，为一个
// 「改两个键」的用途引入重量级依赖不划算；而且 round-trip 序列化同样会丢失
// 用户手写的注释与排版。这里只做三件事：定位节、替换键值、插入键值，
// 其余字节原样保留。

// tomlLine 是一行的解析结果。
type tomlLine struct {
	raw    string
	indent string
	key    string // 裸键（未加引号）；引号键保持引号内的原文
	isKey  bool
	value  string // key = value 的 value 部分（已去掉首尾空白与行尾注释）
	quoted bool   // 键是否带引号
}

// parseTOMLLines 把文档拆成带元信息的行（换行符保留在 raw 里）。
func parseTOMLLines(doc string) []tomlLine {
	raws := splitKeepNewline(doc)
	out := make([]tomlLine, 0, len(raws))
	for _, raw := range raws {
		body := strings.TrimRight(raw, "\r\n")
		l := tomlLine{raw: raw}
		trimmed := strings.TrimLeft(body, " \t")
		l.indent = body[:len(body)-len(trimmed)]
		t := strings.TrimSpace(trimmed)
		if t == "" || strings.HasPrefix(t, "#") {
			out = append(out, l)
			continue
		}
		if strings.HasPrefix(t, "[") {
			l.isKey = false
			l.key = t
			out = append(out, l)
			continue
		}
		eq := indexUnquoted(t, '=')
		if eq < 0 {
			out = append(out, l)
			continue
		}
		k := strings.TrimSpace(t[:eq])
		l.isKey = true
		l.quoted = strings.HasPrefix(k, `"`) || strings.HasPrefix(k, `'`)
		l.key = strings.Trim(k, `"'`)
		l.value = strings.TrimSpace(t[eq+1:])
		out = append(out, l)
	}
	return out
}

func splitKeepNewline(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// indexUnquoted 找第一个不在引号里的 c。
func indexUnquoted(s string, c byte) int {
	var inDouble, inSingle bool
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if inDouble {
				i++
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case c:
			if !inDouble && !inSingle {
				return i
			}
		}
	}
	return -1
}

// sectionRange 返回节 table（含 . 路径）覆盖的行区间 [from, to)。
// 空节名表示「文档开头到第一个表头之前」（顶层键区）。
func sectionRange(lines []tomlLine, table string) (int, int, bool) {
	if table == "" {
		for i, l := range lines {
			if strings.HasPrefix(l.key, "[") && !l.isKey {
				return 0, i, true
			}
		}
		return 0, len(lines), true
	}
	from, found := -1, false
	for i, l := range lines {
		if !strings.HasPrefix(l.key, "[") || l.isKey {
			continue
		}
		name := strings.TrimSpace(strings.Trim(l.key, "[]"))
		if found {
			// 目标节已结束：下一个表头（任意名字）就是边界。
			return from, i, true
		}
		if name == table {
			from, found = i+1, true
		}
	}
	if found {
		return from, len(lines), true
	}
	// 节不存在：返回空区间（from == to），调用方据此走「新建节」分支。
	// 绝不能回落到全文区间——那会把同名字段写到别的节里去。
	return 0, 0, false
}

// TOMLSet 把 table 节的 key 设为 value（value 为已格式化的 TOML 字面量）。
// 节或键不存在时创建；其余行（含注释与排版）原样保留。
func TOMLSet(doc, table, key, value string) (string, error) {
	lines := parseTOMLLines(doc)
	from, to, secFound := sectionRange(lines, table)
	// 键已存在 → 原地替换 value，保留行尾注释。
	// 只在 from..to 这个节的区间里找：同名字段在别的节里很常见
	// （base_url 在多个 provider 节下都有），跨节匹配会写坏用户的其它配置。
	for i := from; i < to && i < len(lines); i++ {
		l := lines[i]
		if !l.isKey || l.key != key {
			continue
		}
		body := strings.TrimRight(l.raw, "\r\n")
		nl := l.raw[len(body):]
		eq := indexUnquoted(body, '=')
		if eq < 0 {
			return doc, fmt.Errorf("agentwire: TOML 键 %s 无法定位等号", key)
		}
		// 保留行尾注释。
		tail := ""
		if hash := indexUnquoted(body[eq+1:], '#'); hash >= 0 {
			tail = " " + strings.TrimSpace(body[eq+1+hash:])
		}
		lines[i].raw = body[:eq+1] + " " + value + tail + nl
		return joinLines(lines), nil
	}
	// 键不存在 → 插到节末尾（跳过尾部空行）。
	ins := tomlLine{raw: key + " = " + value + "\n"}
	pos := to
	if secFound {
		pos = to
		for pos > from && strings.TrimSpace(lines[pos-1].raw) == "" {
			pos--
		}
	} else {
		// 节不存在：追加表头 + 键。
		lines = append(lines,
			tomlLine{raw: "\n"},
			tomlLine{raw: "[" + table + "]\n"},
			ins,
		)
		return joinLines(lines), nil
	}
	out := make([]tomlLine, 0, len(lines)+1)
	out = append(out, lines[:pos]...)
	out = append(out, ins)
	out = append(out, lines[pos:]...)
	return joinLines(out), nil
}

// TOMLGet 读 table 节里 key 的字面量原文（未解引号）。
func TOMLGet(doc, table, key string) (string, bool) {
	lines := parseTOMLLines(doc)
	from, to, _ := sectionRange(lines, table)
	for i := from; i < to && i < len(lines); i++ {
		l := lines[i]
		if l.isKey && l.key == key {
			return strings.TrimSpace(stripTOMLComment(l.value)), true
		}
	}
	return "", false
}

// TOMLUnquote 把 TOML 字符串字面量解成 Go 字符串（非字符串字面量原样返回）。
func TOMLUnquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if s, err := strconv.Unquote(v); err == nil {
			return s
		}
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1]
	}
	return v
}

// TOMLQuote 把字符串写成 TOML 基本字符串字面量。
func TOMLQuote(s string) string { return strconv.Quote(s) }

// stripTOMLComment 去掉值尾部的 # 注释（引号内的 # 不算）。
func stripTOMLComment(v string) string {
	if h := indexUnquoted(v, '#'); h >= 0 {
		return strings.TrimSpace(v[:h])
	}
	return strings.TrimSpace(v)
}

func joinLines(lines []tomlLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.raw)
	}
	return b.String()
}
