// minisign.go minisign 签名的纯 Go 验证（无第三方依赖）。
//
// minisign 文件格式（ https://jedisct1.github.io/minisign/ ）：
//   - 公钥文件：base64(2 字节算法标识 "Ed" + 8 字节 keynum + 32 字节 Ed25519 公钥)
//     第一行注释 "untrusted comment: ..." 跳过。
//   - 签名文件（.minisig）：base64(2 字节 magic "E D"（0x45 0x44 变体）+
//     8 字节 keynum + 64 字节 Ed25519 签名)。
//   - 验签对象：文件内容的 Ed25519 签名（minisign 对**原始字节**签名，
//     不是 hash 签名——与 signify 同族，我们校验 checksums.txt 的完整内容）。
//
// 实现只覆盖「公钥+签名+原文 → 是否匹配」这一条路径，不实现密钥生成与
// 签名侧（CI 用官方 minisign 工具产出，这里只负责拒绝伪造）。
package updater

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
)

// minisigPubLen / minisigSigLen 解码后的公钥/签名固定长度（含算法标识与 keynum）。
const (
	minisigPubLen = 42 // 2 algo + 8 keynum + 32 pubkey
	minisigSigLen = 74 // 2 magic + 8 keynum + 64 signature
)

// VerifyMinisign 用 base64 编码的 minisign 公钥校验 .minisig 签名对 content 的
// 有效性。pubB64 / sigB64 均为 minisign 文件里「untrusted comment」下一行的
// base64 字符串（多行时拼接所有非注释行）。
func VerifyMinisign(pubB64, sigB64 string, content []byte) error {
	pub, err := decodeMinisignLines(pubB64)
	if err != nil {
		return fmt.Errorf("公钥解析: %w", err)
	}
	sig, err := decodeMinisignLines(sigB64)
	if err != nil {
		return fmt.Errorf("签名解析: %w", err)
	}
	if len(pub) != minisigPubLen {
		return fmt.Errorf("公钥长度 %d != %d（不是 minisign 公钥）", len(pub), minisigPubLen)
	}
	if len(sig) != minisigSigLen {
		return fmt.Errorf("签名长度 %d != %d（不是 minisign 签名）", len(sig), minisigSigLen)
	}
	// keynum 必须一致（公钥与签名不是同一把钥匙即拒绝——防止拿别的签名来凑）。
	for i := 2; i < 10; i++ {
		if pub[i] != sig[i] {
			return fmt.Errorf("公钥与签名的 keynum 不一致（签名不是此公钥产出）")
		}
	}
	pubKey := ed25519.PublicKey(pub[10:42])
	sigBytes := sig[10:74]
	if !ed25519.Verify(pubKey, content, sigBytes) {
		return fmt.Errorf("签名校验失败（checksums.txt 内容与签名不匹配，产物可能被篡改）")
	}
	return nil
}

// decodeMinisignLines 解析 minisign 文本格式：跳过以「untrusted comment:」或
// 「trusted comment:」开头的注释行，拼接其余行做一次 base64 解码。
func decodeMinisignLines(s string) ([]byte, error) {
	var payload strings.Builder
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "comment:") {
			continue
		}
		payload.WriteString(line)
	}
	if payload.Len() == 0 {
		return nil, fmt.Errorf("no base64 payload line")
	}
	return base64.StdEncoding.DecodeString(payload.String())
}
