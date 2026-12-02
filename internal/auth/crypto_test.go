package auth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestAuth 造一个带完整字段的 Auth，指向临时目录里的文件。
func newTestAuth(t *testing.T) *Auth {
	t.Helper()
	dir := t.TempDir()
	return &Auth{
		AccessToken:  "at-secret-value",
		RefreshToken: "rt-secret-value",
		ExpiresAt:    1893456000,
		Domain:       "copilot.tencent.com",
		realm:        "cn",
		UID:          "u-1234",
		EnterpriseID: "ent-1",
		Nickname:     "测试号",
		DeviceToken:  "dt-secret",
		tags:         []string{"主力"},
		FilePath:     filepath.Join(dir, "workbuddy-u-1234.json"),
	}
}

// TestEncryptRoundTrip 钉死：配了 secret_key 时，落盘是加密信封，解析回来字段全等。
func TestEncryptRoundTrip(t *testing.T) {
	SetSecretKey("test-secret-key")
	t.Cleanup(func() { SetSecretKey("") })

	a := newTestAuth(t)
	if err := a.SaveAtomic(); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}

	raw, err := os.ReadFile(a.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	// 1) 落盘必须是信封，且**不含任何明文 token**
	if !looksEncrypted(raw) {
		t.Fatalf("配了 secret_key 应落盘为加密信封，得 %s", raw)
	}
	for _, secret := range []string{"at-secret-value", "rt-secret-value", "dt-secret", "测试号", "u-1234"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("加密文件不应包含明文 %q", secret)
		}
	}

	// 2) 解析回来字段全等
	got, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.AccessToken != a.AccessToken || got.RefreshToken != a.RefreshToken ||
		got.UID != a.UID || got.Nickname != a.Nickname || got.DeviceToken != a.DeviceToken ||
		got.Domain != a.Domain || got.EnterpriseID != a.EnterpriseID {
		t.Errorf("往返后字段不一致:\n got=%+v\nwant=%+v", got, a)
	}
	if got.ExpiresAt != a.ExpiresAt {
		t.Errorf("expiresAt 往返不一致: got=%d want=%d", got.ExpiresAt, a.ExpiresAt)
	}
	if len(got.TagsValue()) != 1 || got.TagsValue()[0] != "主力" {
		t.Errorf("tags 往返不一致: %v", got.TagsValue())
	}
}

// TestPlaintextBackwardCompat 钉死：不配密钥时行为与历史完全一致（明文可读、可解析）。
func TestPlaintextBackwardCompat(t *testing.T) {
	SetSecretKey("") // 显式关闭

	a := newTestAuth(t)
	if err := a.SaveAtomic(); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}
	raw, err := os.ReadFile(a.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if looksEncrypted(raw) {
		t.Fatal("未配 secret_key 不应加密")
	}
	// 插件可读的明文契约：必须有嵌套形 auth / account
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("明文应仍是合法 JSON: %v", err)
	}
	if _, ok := doc["auth"]; !ok {
		t.Error("明文文件应保留嵌套形 auth 键（插件契约）")
	}
	got, err := Parse(raw)
	if err != nil || got.AccessToken != a.AccessToken {
		t.Errorf("明文解析失败: %v", err)
	}
}

// TestEncryptedFileWithoutKey 钉死：未配密钥读加密文件 → 明确的配置指引错误，而不是"解析失败"。
func TestEncryptedFileWithoutKey(t *testing.T) {
	SetSecretKey("the-key")
	a := newTestAuth(t)
	if err := a.SaveAtomic(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(a.FilePath)

	SetSecretKey("") // 换掉密钥（模拟另一台机器 / 忘了配）
	_, err := Parse(raw)
	if err != errNoSecretKey {
		t.Errorf("未配密钥读加密文件应返回 errNoSecretKey，得 %v", err)
	}
	if !strings.Contains(err.Error(), "secret_key") {
		t.Errorf("错误信息应提示 secret_key，得 %q", err.Error())
	}
}

// TestWrongSecretKey 钉死：密钥不匹配 → errBadSecretKey，绝不解出垃圾数据。
func TestWrongSecretKey(t *testing.T) {
	SetSecretKey("right-key")
	a := newTestAuth(t)
	if err := a.SaveAtomic(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(a.FilePath)

	SetSecretKey("wrong-key")
	t.Cleanup(func() { SetSecretKey("") })
	_, err := Parse(raw)
	if err != errBadSecretKey {
		t.Errorf("错误密钥应返回 errBadSecretKey，得 %v", err)
	}
}

// TestMixedDirLoad 钉死：目录里明文与加密文件共存时 LoadDir 全部读到
// （加密是逐文件的，滚动升级期不会丢账号）。
func TestMixedDirLoad(t *testing.T) {
	SetSecretKey("")
	dir := t.TempDir()
	plain := &Auth{AccessToken: "at-plain", RefreshToken: "rt-plain", ExpiresAt: 1893456000,
		Domain: "copilot.tencent.com", UID: "u-plain", FilePath: filepath.Join(dir, "workbuddy-u-plain.json")}
	if err := plain.SaveAtomic(); err != nil {
		t.Fatal(err)
	}

	SetSecretKey("mixed-key")
	t.Cleanup(func() { SetSecretKey("") })
	enc := &Auth{AccessToken: "at-enc", RefreshToken: "rt-enc", ExpiresAt: 1893456000,
		Domain: "copilot.tencent.com", UID: "u-enc", FilePath: filepath.Join(dir, "workbuddy-u-enc.json")}
	if err := enc.SaveAtomic(); err != nil {
		t.Fatal(err)
	}

	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应读到 2 个账号（1 明文 + 1 加密），得 %d", len(got))
	}
	seen := map[string]string{}
	for _, a := range got {
		seen[a.UID] = a.AccessToken
	}
	if seen["u-plain"] != "at-plain" || seen["u-enc"] != "at-enc" {
		t.Errorf("账号内容不符: %v", seen)
	}
}

// TestEncryptionEnabled 钉死开关语义。
func TestEncryptionEnabled(t *testing.T) {
	SetSecretKey("")
	if EncryptionEnabled() {
		t.Error("空密钥应关闭加密")
	}
	SetSecretKey("x")
	if !EncryptionEnabled() {
		t.Error("非空密钥应开启加密")
	}
	SetSecretKey("")
}

// TestSecretKeyDerivation 钉死：不同长度密钥都派生为 32 字节，同输入同输出（确定性）。
func TestSecretKeyDerivation(t *testing.T) {
	SetSecretKey("a")
	k1 := secretKey.Load()
	SetSecretKey("a")
	k2 := secretKey.Load()
	if k1 == nil || k2 == nil || *k1 != *k2 {
		t.Error("同一密钥应派生出相同的 32 字节")
	}
	SetSecretKey("a-much-longer-key-value-here")
	if secretKey.Load() == nil {
		t.Error("长密钥也应可用")
	}
	SetSecretKey("")
}

// TestLoadDirMissingKeyKeepsAccountOut 钉死：LoadDir 遇加密文件但无密钥时，
// 账号不进池（而不是静默用空凭据），且不 panic。
func TestLoadDirMissingKeyKeepsAccountOut(t *testing.T) {
	SetSecretKey("k1")
	dir := t.TempDir()
	a := &Auth{AccessToken: "at", RefreshToken: "rt", ExpiresAt: 1893456000,
		Domain: "copilot.tencent.com", realm: "cn", UID: "u-enc", FilePath: filepath.Join(dir, "workbuddy-u-enc.json")}
	if err := a.SaveAtomic(); err != nil {
		t.Fatal(err)
	}

	SetSecretKey("") // 无密钥
	t.Cleanup(func() { SetSecretKey("") })
	got, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir 不应返回错误（单文件失败只记日志），得 %v", err)
	}
	if len(got) != 0 {
		t.Errorf("无密钥时加密账号不应进池，得 %d 个", len(got))
	}
}

// TestMigrationEncryptsPlaintextAndScrubsBak 钉死存量迁移：启用加密后 LoadDir
// 把明文文件重写为加密，并删除明文 .bak（否则 token 仍以明文躺在盘上）。
func TestMigrationEncryptsPlaintextAndScrubsBak(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workbuddy-u-mig.json")
	plain := `{"auth":{"accessToken":"at-mig","refreshToken":"rt-mig","expiresAt":1893456000,"domain":"copilot.tencent.com","realm":"cn"},"account":{"uid":"u-mig","nickname":"迁移号"}}`
	if err := os.WriteFile(path, []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}
	// 造一份明文 .bak（模拟历史 WriteKeep 留下的）
	if err := os.WriteFile(path+".bak", []byte(plain), 0o600); err != nil {
		t.Fatal(err)
	}

	SetSecretKey("mig-key")
	t.Cleanup(func() { SetSecretKey("") })
	got, err := LoadDir(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("应读到 1 个账号: n=%d err=%v", len(got), err)
	}

	cur, _ := os.ReadFile(path)
	if !looksEncrypted(cur) {
		t.Error("存量明文文件应被迁移为加密")
	}
	if strings.Contains(string(cur), "at-mig") {
		t.Error("迁移后不应残留明文 token")
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		bak, _ := os.ReadFile(path + ".bak")
		if !looksEncrypted(bak) {
			t.Error("明文 .bak 应被删除或已加密")
		}
	}
}
