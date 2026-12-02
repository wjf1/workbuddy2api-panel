// targz.go tar.gz 产物解压（标准库实现——产物是 CI 打的单文件 tar.gz，
// archive/tar + compress/gzip 是标准库，不存在依赖膨胀问题）。
package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// extractTarGzImpl 解 tar.gz 取第一个普通文件（产物约定：单二进制，名字无
// 版本号如 wb2api / wb2api-panel）。上限 256MB 防异常包。
func extractTarGzImpl(blob []byte) ([]byte, string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, "", fmt.Errorf("invalid gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", fmt.Errorf("tar read: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == "" || strings.HasPrefix(base, ".") {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 256<<20))
		if err != nil {
			return nil, "", fmt.Errorf("read %s: %w", hdr.Name, err)
		}
		return data, base, nil
	}
	return nil, "", fmt.Errorf("tar.gz 内未找到普通文件（产物结构变化？）")
}
