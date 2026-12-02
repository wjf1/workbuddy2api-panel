// Package updater 带签名校验的一键更新：从 GitHub Release 拉取最新产物，
// 验证 minisign 签名后替换当前可执行文件并重启。
//
// 信任链：内嵌公钥（构建期经 -X 注入或默认值）→ checksums.txt.minisig 签名
// → checksums.txt 内各产物 sha256 → 解压后二进制。任一环节不匹配即拒绝替换。
//
// Windows 特殊性：运行中的 exe 被锁定不可覆盖写，但**可以改名**。替换流程
// 为「新文件写 <exe>.new → 旧文件改名 <exe>.bak → .new 改名回原名 → 启动新
// 进程并退出当前进程」。改名而非直接覆盖，失败时 .bak 即是回滚点。
package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"
)

// ReleaseInfo 一次 update 检查的结果。
type ReleaseInfo struct {
	Tag      string // 远端最新 tag（如 "v1.24.0"）
	Version  string // tag 剥 v 前缀
	Current  string // 当前运行版本（appVersion 的 X.Y.Z 部分）
	Newer    bool   // 远端比当前新（semver 数值比较，不含后缀）
	AssetURL string // 当前平台的产物下载地址（zip/tar.gz）
	SigURL   string // checksums.txt.minisig 下载地址
	SumsURL  string // checksums.txt 下载地址
}

// httpClient 检查与下载共用（30s 总超时，与 loginHTTP 同口径）。
var httpClient = &http.Client{Timeout: 30 * time.Second}

// LatestRelease 查询 owner/repo 的最新 Release 并定位当前平台产物。
// currentVersion 为 appVersion 的数值部分（"1.24.0"，panel 后缀由调用方剥）。
func LatestRelease(owner, repo, currentVersion string) (*ReleaseInfo, error) {
	api := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", owner, repo)
	req, err := http.NewRequest(http.MethodGet, api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wb2api-panel-updater")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("release api: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release api: http %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("release api: decode: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("release api: empty tag_name")
	}

	info := &ReleaseInfo{
		Tag:     rel.TagName,
		Version: strings.TrimPrefix(rel.TagName, "v"),
		Current: currentVersion,
		Newer:   semverLess(currentVersion, strings.TrimPrefix(rel.TagName, "v")),
	}
	wantAsset := assetNameForGOOS(rel.TagName)
	for _, a := range rel.Assets {
		switch a.Name {
		case wantAsset:
			info.AssetURL = a.URL
		case "checksums.txt":
			info.SumsURL = a.URL
		case "checksums.txt.minisig":
			info.SigURL = a.URL
		}
	}
	if info.AssetURL == "" {
		return nil, fmt.Errorf("release %s 缺少当前平台产物 %s", rel.TagName, wantAsset)
	}
	if info.SumsURL == "" || info.SigURL == "" {
		return nil, fmt.Errorf("release %s 缺少 checksums.txt 或其签名（老产物无签名链，拒绝自动更新）", rel.TagName)
	}
	return info, nil
}

// assetNameForGOOS 当前平台对应的产物文件名（与 go-binaries.yml 的打包命名对齐）。
func assetNameForGOOS(tag string) string {
	v := strings.TrimPrefix(tag, "v")
	switch runtime.GOOS {
	case "windows":
		return fmt.Sprintf("wb2api-panel-v%s-windows-amd64.zip", v)
	case "darwin":
		if runtime.GOARCH == "arm64" {
			return fmt.Sprintf("wb2api-panel-v%s-darwin-arm64.tar.gz", v)
		}
		return fmt.Sprintf("wb2api-panel-v%s-darwin-amd64.tar.gz", v)
	default: // linux
		if runtime.GOARCH == "arm64" {
			return fmt.Sprintf("wb2api-panel-v%s-linux-arm64.tar.gz", v)
		}
		return fmt.Sprintf("wb2api-panel-v%s-linux-amd64.tar.gz", v)
	}
}

// semverLess 纯数值 semver 比较（"1.23.1" < "1.24.0"）。非三段数字时按字符串
// 比较兜底（不阻断，宁可误报有新版本也不漏报）。
func semverLess(a, b string) bool {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		na, nb := 0, 0
		if i < len(pa) {
			fmt.Sscanf(pa[i], "%d", &na)
		}
		if i < len(pb) {
			fmt.Sscanf(pb[i], "%d", &nb)
		}
		if na != nb {
			return na < nb
		}
	}
	return false
}

// sha256Hex 计算字节内容的 sha256 十六进制（checksums.txt 比对用）。
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// download 拉取 URL 内容（上限 512MB，产物约 12MB，上限给未来增长留量）。
func download(url string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "wb2api-panel-updater")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: http %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// VerifyChecksums 解析 checksums.txt 并返回 name→sha256 映射。
// 行格式：`<sha256>  <filename>`（sha256sum 标准输出）。
func ParseChecksums(raw []byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 || len(parts[0]) != 64 {
			continue
		}
		out[parts[1]] = parts[0]
	}
	return out
}
