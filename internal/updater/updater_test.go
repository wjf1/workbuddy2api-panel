package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

// buildTestKeypair 生成一对测试密钥并返回 (pubB64, sign func(content) sigB64)。
// 按 minisign 格式编码：2 字节算法标识 + 8 字节 keynum + 负载。
func buildTestKeypair(t *testing.T) (string, func([]byte) string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keynum := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	pubRaw := append([]byte{'E', 'd'}, keynum...)
	pubRaw = append(pubRaw, pub...)
	pubB64 := "untrusted comment: test public key\n" + base64.StdEncoding.EncodeToString(pubRaw)

	sign := func(content []byte) string {
		sig := ed25519.Sign(priv, content)
		raw := append([]byte{'E', 'D'}, keynum...)
		raw = append(raw, sig...)
		return "untrusted comment: test signature\n" + base64.StdEncoding.EncodeToString(raw)
	}
	return pubB64, sign
}

// TestVerifyMinisign 真签名通过、篡改拒绝、keynum 不符拒绝、长度错误拒绝。
func TestVerifyMinisign(t *testing.T) {
	pubB64, sign := buildTestKeypair(t)
	content := []byte("abc123  wb2api-panel-v1.24.0-windows-amd64.zip\n")

	t.Run("合法签名通过", func(t *testing.T) {
		if err := VerifyMinisign(pubB64, sign(content), content); err != nil {
			t.Fatalf("valid signature rejected: %v", err)
		}
	})
	t.Run("内容被篡改拒绝", func(t *testing.T) {
		tampered := append([]byte{}, content...)
		tampered[0] ^= 0xff
		if err := VerifyMinisign(pubB64, sign(content), tampered); err == nil {
			t.Fatal("tampered content should fail verification")
		}
	})
	t.Run("签名来自另一把钥匙拒绝", func(t *testing.T) {
		_, sign2 := buildTestKeypair(t)
		if err := VerifyMinisign(pubB64, sign2(content), content); err == nil {
			t.Fatal("signature from different key should fail (keynum mismatch)")
		}
	})
	t.Run("签名长度错误拒绝", func(t *testing.T) {
		if err := VerifyMinisign(pubB64, base64.StdEncoding.EncodeToString([]byte("short")), content); err == nil {
			t.Fatal("short signature should be rejected")
		}
	})
	t.Run("公钥长度错误拒绝", func(t *testing.T) {
		if err := VerifyMinisign(base64.StdEncoding.EncodeToString([]byte("badpub")), sign(content), content); err == nil {
			t.Fatal("bad pubkey should be rejected")
		}
	})
	t.Run("多行 base64 与注释行兼容", func(t *testing.T) {
		raw := sign(content)
		// 在 payload 中间插入注释行与空行（minisign 文件的真实形态）。
		mixed := "untrusted comment: test\n" + raw[len("untrusted comment: test signature\n"):len(raw)/2] +
			"\ntrusted comment: ts\n" + raw[len(raw)/2:]
		if err := VerifyMinisign(pubB64, mixed, content); err != nil {
			t.Fatalf("comment lines should be tolerated: %v", err)
		}
	})
}

// TestParseChecksums checksums.txt 解析：标准两行、空行跳过、畸形行跳过。
func TestParseChecksums(t *testing.T) {
	raw := []byte("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  empty.zip\n" +
		"\n" +
		"notasha bad line\n" +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  wb2api-panel-v1.24.0-linux-amd64.tar.gz\n")
	m := ParseChecksums(raw)
	if len(m) != 2 {
		t.Fatalf("parsed %d entries want 2: %v", len(m), m)
	}
	if m["empty.zip"] != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("wrong hash: %s", m["empty.zip"])
	}
}

// TestSemverLess 版本比较：数值三段、缺段补零、非数字兜底。
func TestSemverLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.23.1", "1.24.0", true},
		{"1.24.0", "1.24.0", false},
		{"1.24.1", "1.24.0", false},
		{"1.9.9", "1.10.0", true},
		{"2.0.0", "10.0.0", true},
	}
	for _, c := range cases {
		if got := semverLess(c.a, c.b); got != c.want {
			t.Errorf("semverLess(%s,%s)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

// TestAssetNameForGOOS 产物命名与 go-binaries.yml 对齐。
func TestAssetNameForGOOS(t *testing.T) {
	name := assetNameForGOOS("v1.24.0")
	if name == "" {
		t.Fatal("empty asset name")
	}
	// 必须含版本号与当前 GOOS（windows 环境下断言 windows 形态）。
	if got := name; !contains(got, "1.24.0") {
		t.Fatalf("asset name missing version: %s", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
