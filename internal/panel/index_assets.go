// index_assets.go 面板静态资源的内容指纹缓存。
//
// 问题：go:embed 的文件没有 mtime，`Cache-Control: no-cache` 让浏览器每次回源协商，
// 但服务端又不给 ETag 可协商——等于每次全量下载 app.js（~160KB）；升级时浏览器若
// 启发式缓存了旧 app.js，与新 index.html 拼出半新半旧的界面（index.go 注释里描述的白屏）。
//
// 解法（参照 yetone/magpie 的 revalidated 中间件）分两段：
//   - 不带 ?v=：ETag = sha256 前 12 字节 + `no-cache`，浏览器带 If-None-Match 协商，
//     内容未变回 304（零 body）；
//   - 带 ?v= 且与当前内容 hash 一致：`max-age=31536000, immutable`，一年内不再回源。
//     index.html 里的 <script src="/panel/app.js?v=xxxxxx"> 由 versionedIndex 注入，
//     内容一变 hash 就变，URL 随之变化，旧缓存自然失效；
//   - 带 ?v= 但不匹配（旧页面引用了已被替换的资源）：强制 no-cache，绝不 immutable。
//
// go:embed 的内容在进程生命周期内不变，hash 算一次缓存在 sync.Map 里。
package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"sync"
)

// assetBytes 把嵌入资源名映射到字节切片（serveAsset 按 name 取）。
var assetBytes = map[string][]byte{
	"index.html": indexHTML,
	"logic.js":   logicJS,
	"app.js":     appJS,
}

var assetHashes sync.Map // name(string) → hash(string)

// assetHash 返回嵌入资源的内容 hash（sha256 前 12 字节 hex），按名缓存。
func assetHash(name string) string {
	if v, ok := assetHashes.Load(name); ok {
		return v.(string)
	}
	b, ok := assetBytes[name]
	if !ok {
		return ""
	}
	sum := sha256.Sum256(b)
	h := hex.EncodeToString(sum[:])[:12]
	assetHashes.Store(name, h)
	return h
}

// assetRe 匹配 index.html 里引用的本地脚本，给它们加 ?v= 指纹。
// index.html 用的是相对路径（src="logic.js"，页面本身挂在 /panel/ 下），所以只匹配
// 不以 http:/https:/​/​./ 开头的裸 *.js 文件名，不碰外链与绝对路径。
var assetRe = regexp.MustCompile(`(src)="((?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+\.js)"`)

// versionedIndex 把 index.html 里引用的本地脚本加上 ?v=<hash 前 6 字节>。
// 每次基于原文生成，不原地改 indexHTML（否则会变成 ?v=xxx?v=xxx）。
func versionedIndex() []byte {
	return assetRe.ReplaceAllFunc(indexHTML, func(m []byte) []byte {
		sub := assetRe.FindSubmatch(m)
		name := string(sub[2]) // "app.js"
		h := assetHash(name)
		if h == "" {
			return m // 不在嵌入表里的（不存在的情形），原样保留
		}
		out := make([]byte, 0, len(m)+10)
		out = append(out, sub[1]...)
		out = append(out, `="`...)
		out = append(out, sub[2]...)
		out = append(out, `?v=`...)
		out = append(out, h[:6]...)
		out = append(out, `"`...)
		return out
	})
}

// serveAsset 输出一个嵌入脚本，按 ?v= 是否匹配决定缓存策略。
func serveAsset(w http.ResponseWriter, r *http.Request, name, contentType string) {
	h := assetHash(name)
	if h == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if v := r.URL.Query().Get("v"); v != "" {
		if v == h[:6] {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// 过期指纹：内容已变，绝不能让浏览器长期缓存这个响应。
			noCache(w)
		}
	} else {
		noCache(w)
		w.Header().Set("ETag", `"`+h+`"`)
		if r.Header.Get("If-None-Match") == `"`+h+`"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(assetBytes[name])
}
