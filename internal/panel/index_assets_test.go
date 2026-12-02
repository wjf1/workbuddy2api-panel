package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAssetFingerprintCache 钉死内容指纹缓存的三条路径：
// 无 ?v= 走 ETag 协商；?v= 匹配走 immutable；?v= 过期回退 no-cache（绝不长期缓存）。
func TestAssetFingerprintCache(t *testing.T) {
	p := &Panel{}
	get := func(path string, hdr map[string]string, h http.HandlerFunc) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}

	for _, name := range []string{"app.js", "logic.js"} {
		h := assetHash(name)
		if len(h) != 12 {
			t.Fatalf("%s hash 应为 12 位 hex，得 %q", name, h)
		}
		var handler http.HandlerFunc
		if name == "app.js" {
			handler = p.appScript
		} else {
			handler = p.logicScript
		}

		// 1) 无 ?v=：200 + ETag + no-cache
		r := get("/panel/"+name, nil, handler)
		if r.Code != 200 || r.Header().Get("ETag") != `"`+h+`"` {
			t.Errorf("%s 无 ?v= 应回 ETag，得 code=%d etag=%q", name, r.Code, r.Header().Get("ETag"))
		}
		if !strings.Contains(r.Header().Get("Cache-Control"), "no-cache") {
			t.Errorf("%s 无 ?v= 应 no-cache，得 %q", name, r.Header().Get("Cache-Control"))
		}

		// 2) If-None-Match 命中：304 零 body
		r = get("/panel/"+name, map[string]string{"If-None-Match": `"` + h + `"`}, handler)
		if r.Code != http.StatusNotModified || r.Body.Len() != 0 {
			t.Errorf("%s ETag 命中应 304 无 body，得 code=%d len=%d", name, r.Code, r.Body.Len())
		}

		// 3) ?v= 匹配：immutable 一年
		r = get("/panel/"+name+"?v="+h[:6], nil, handler)
		cc := r.Header().Get("Cache-Control")
		if !strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=31536000") {
			t.Errorf("%s ?v= 匹配应 immutable，得 %q", name, cc)
		}

		// 4) ?v= 过期：必须 no-cache，绝不 immutable
		r = get("/panel/"+name+"?v=deadbe", nil, handler)
		cc = r.Header().Get("Cache-Control")
		if strings.Contains(cc, "immutable") || !strings.Contains(cc, "no-cache") {
			t.Errorf("%s ?v= 过期应 no-cache，得 %q", name, cc)
		}
		if r.Code != 200 || r.Body.Len() == 0 {
			t.Errorf("%s ?v= 过期应 200 全量，得 code=%d", name, r.Code)
		}

		// CSP 等安全头在指纹路径上也要在
		if r.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s 应带 CSP 头", name)
		}
	}
}

// TestVersionedIndexInjectsBothScripts 钉死 index.html 里两个脚本都注入了正确指纹，
// 且 logic.js 排在 app.js 之前（加载顺序是白屏红线）。
func TestVersionedIndexInjectsBothScripts(t *testing.T) {
	out := string(versionedIndex())
	// 从原文取脚本名（输出里已带 ?v=，不再匹配 assetRe）。
	scriptTags := assetRe.FindAllStringSubmatch(string(indexHTML), -1)
	if len(scriptTags) != 2 {
		t.Fatalf("index.html 应有且只有 2 个本地脚本引用，得 %d: %v", len(scriptTags), scriptTags)
	}
	for _, m := range scriptTags {
		name := m[2]
		want := `src="` + name + `?v=` + assetHash(name)[:6] + `"`
		if !strings.Contains(out, want) {
			t.Errorf("index.html 应注入 %q", want)
		}
		if strings.Contains(out, `src="`+name+`"`) {
			t.Errorf("index.html 不应残留无指纹的 %s 引用", name)
		}
	}
	if strings.Index(out, "logic.js?v=") > strings.Index(out, "app.js?v=") {
		t.Error("logic.js 必须排在 app.js 之前")
	}
	// 幂等：不原地改 indexHTML
	if string(versionedIndex()) != out {
		t.Error("versionedIndex 应幂等")
	}
	if strings.Count(out, "?v=?v=") > 0 {
		t.Error("不应重复注入指纹")
	}
	// index 自身 no-cache（版本入口）
	p := &Panel{}
	rec := httptest.NewRecorder()
	p.index(rec, httptest.NewRequest(http.MethodGet, "/panel/", nil))
	cc := rec.Header().Get("Cache-Control")
	if !strings.Contains(cc, "no-cache") || strings.Contains(cc, "immutable") {
		t.Errorf("index.html 应始终 no-cache，得 %q", cc)
	}
}
