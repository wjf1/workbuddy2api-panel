// apply.go 下载 → 验签 → 解压 → 替换主流程。
//
// 完整信任链（任一环节失败即终止，不替换）：
//  1. checksums.txt.minisig 用内嵌公钥验签（伪造 Release 或中间人改包即拒绝）
//  2. checksums.txt 里当前平台产物的 sha256 与下载字节比对
//  3. zip/tar.gz 解压取二进制本体，再核一次其 sha256 是否落在 checksums 集合里
//     （防「压缩包是真的、里面的 exe 被换」——解压结果必须能被签名覆盖的清单证明）
//  4. 写 <exe>.new → 旧文件改名 <exe>.bak → .new 改名回原名
//
// Windows 锁定语义：运行中的 exe 可改名不可覆盖写。改动名顺序保证任意一步
// 崩溃后现场可手工恢复（.bak 始终在，原名要么还是旧版要么已是新版）。
package updater

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ApplyResult 一次成功替换的汇报（给面板 UI 与日志）。
type ApplyResult struct {
	FromVersion string // 替换前版本
	ToTag       string // 替换到的 tag（如 "v1.24.0"）
	ExePath     string // 被替换的可执行文件绝对路径
	BackupPath  string // 旧版备份路径（<exe>.bak，回滚点）
	Bytes       int    // 新二进制大小
}

// Apply 执行完整更新流程。pubKeyB64 为内嵌的 minisign 公钥（构建期注入；
// 空 = 未启用签名链，拒绝自动更新——宁可不更新也不做无验签替换）。
// exePath 为当前可执行文件路径（os.Executable 的解析结果）。
func Apply(info *ReleaseInfo, pubKeyB64, exePath string) (*ApplyResult, error) {
	if strings.TrimSpace(pubKeyB64) == "" {
		return nil, fmt.Errorf("未配置 minisign 公钥（构建期 -X updater.PubKey 注入），拒绝无验签自动更新")
	}
	if info == nil || !info.Newer {
		return nil, fmt.Errorf("远端版本不比当前新，无需更新")
	}

	// 1) 签名链：先拉签名与清单，验签通过再下载产物（先小后大，拒绝早）。
	sigRaw, err := download(info.SigURL, 1<<20)
	if err != nil {
		return nil, err
	}
	sumsRaw, err := download(info.SumsURL, 1<<20)
	if err != nil {
		return nil, err
	}
	if err := VerifyMinisign(pubKeyB64, string(sigRaw), sumsRaw); err != nil {
		return nil, fmt.Errorf("checksums.txt 验签失败: %w", err)
	}
	sums := ParseChecksums(sumsRaw)
	assetName := assetNameForGOOS(info.Tag)
	wantSum, ok := sums[assetName]
	if !ok {
		return nil, fmt.Errorf("checksums.txt 不含当前平台产物 %s（签名链完整但清单缺项）", assetName)
	}

	// 2) 下载产物并核对 sha256。
	blob, err := download(info.AssetURL, 512<<20)
	if err != nil {
		return nil, err
	}
	if got := sha256Hex(blob); got != wantSum {
		return nil, fmt.Errorf("产物 sha256 不匹配（download=%s want=%s）：可能被篡改", got, wantSum)
	}

	// 3) 解压取二进制本体，其 sha256 必须在清单集合内（zip/tar.gz 的二进制
	// 由构建机以产物名归档，清单里含压缩包名；二进制本体名字不带版本号）。
	bin, binName, err := extractBinary(assetName, blob)
	if err != nil {
		return nil, err
	}
	binSum := sha256Hex(bin)
	var binOK bool
	for _, sum := range sums {
		if sum == binSum {
			binOK = true
			break
		}
	}
	if !binOK {
		return nil, fmt.Errorf("解压出的二进制 %s（sha256=%s）不在签名清单内，拒绝替换", binName, binSum)
	}

	// 4) 替换：.new → 原名改名 .bak → .new 改名原名。
	newPath := exePath + ".new"
	bakPath := exePath + ".bak"
	if err := os.WriteFile(newPath, bin, 0o755); err != nil {
		return nil, fmt.Errorf("写 %s: %w", newPath, err)
	}
	// 旧 .bak 清理：上轮替换留下的备份若还在，先删掉（否则 Rename 在 Windows
	// 上会失败——rename 不覆盖已存在目标）。删失败不阻断（可能首次替换）。
	_ = os.Remove(bakPath)
	if err := os.Rename(exePath, bakPath); err != nil {
		_ = os.Remove(newPath)
		return nil, fmt.Errorf("旧版本改名到 %s 失败（回滚点缺失，终止替换）: %w", bakPath, err)
	}
	if err := os.Rename(newPath, exePath); err != nil {
		// 原名已经空了：把 .bak 改回来，恢复原状。
		_ = os.Rename(bakPath, exePath)
		return nil, fmt.Errorf("新版本落位失败（已回滚到旧版）: %w", err)
	}
	return &ApplyResult{
		FromVersion: info.Current,
		ToTag:       info.Tag,
		ExePath:     exePath,
		BackupPath:  bakPath,
		Bytes:       len(bin),
	}, nil
}

// extractBinary 从 zip 或 tar.gz 取出唯一的可执行文件（zip 内 *.exe 或唯一文件；
// tar.gz 取第一个普通文件）。返回内容、文件名与错误。
func extractBinary(assetName string, blob []byte) ([]byte, string, error) {
	if strings.HasSuffix(assetName, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
		if err != nil {
			return nil, "", fmt.Errorf("invalid zip: %w", err)
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			base := filepath.Base(f.Name)
			if strings.HasSuffix(strings.ToLower(base), ".exe") || len(zr.File) == 1 {
				rc, err := f.Open()
				if err != nil {
					return nil, "", err
				}
				defer rc.Close()
				data, err := io.ReadAll(io.LimitReader(rc, 256<<20))
				return data, base, err
			}
		}
		return nil, "", fmt.Errorf("zip 内未找到 .exe（产物结构变化？）")
	}
	// tar.gz 路径：用手写解析（避免 archive/tar + compress/gzip 两个大包进
	// updater——产物是 CI 打的 tar.gz，结构规整）。
	return extractTarGz(blob)
}

// extractTarGz 解 tar.gz 取第一个普通文件（产物 tar.gz 只有单个二进制）。
func extractTarGz(blob []byte) ([]byte, string, error) {
	return extractTarGzImpl(blob)
}

// RestartSelf 启动同路径新进程并让当前进程退出。由面板 handler 在响应 200 后
// 异步调用：先 writeJSON 再 restart，客户端拿到的仍是旧进程写的正常响应。
func RestartSelf(exePath string) error {
	return restartSelfImpl(exePath)
}
