package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/linguo2625469/workbuddy2api-panel/internal/logx"
	"github.com/linguo2625469/workbuddy2api-panel/internal/safefile"
)

// auths/*.json 的可选加密。
//
// 背景：本仓库的 auth 文件含 refreshToken（一次性消费、可换新 accessToken），
// 明文落盘意味着拿到文件即可完整接管账号。参照 magpie——它的 API key 也是明文
// 0600，但订阅型 OAuth token 走系统 keychain；本仓库没有 keychain 抽象，
// 用 config.secret_key 提供等价的「至少别是明文」保护。
//
// 为什么是可选的：auths/*.json 是**插件可读的明文契约**（嵌套形 {auth, account}），
// 加密会打破它。配了 secret_key 才加密，不配保持现状——既有部署零回归，
// 需要保护的部署显式开启。
//
// 信封格式（单行 JSON，与明文 auth 文件形状可区分）：
//
//	{"enc":"aes-256-gcm","nonce":"<b64>","data":"<b64>"}
//
// Parse 先探测 enc 键：有则解密后再走原解析逻辑，没有则按明文处理。
// 因此 LoadDir / doctor / credit 全部零改动——它们只调 Parse。

// errNoSecretKey 表示遇到加密文件但未配置密钥。
var errNoSecretKey = errors.New("auth 文件已加密，但未配置 secret_key（config.json 的 secret_key，或 env WB2A_SECRET_KEY）")

// errBadSecretKey 表示密钥不匹配（解密失败）。
var errBadSecretKey = errors.New("secret_key 与 auth 文件的加密密钥不匹配")

// secretKey 是当前生效的密钥（32 字节，由 SetSecretKey 派生）。nil = 不加密。
// 用 atomic.Pointer 避免与 Parse/SaveAtomic 的并发读竞争。
var secretKey atomic.Pointer[[32]byte]

// SetSecretKey 设置加密密钥（任意长度字符串，内部 SHA-256 派生 32 字节）。
// 传空串 = 关闭加密（此后新写文件为明文，已有加密文件将无法读取）。
// 应在加载 auth 目录之前调用一次（server/doctor/credit 的启动阶段）。
func SetSecretKey(s string) {
	if s == "" {
		secretKey.Store(nil)
		return
	}
	k := sha256.Sum256([]byte(s))
	secretKey.Store(&k)
}

// EncryptionEnabled 返回当前是否启用了加密（给 doctor / 面板提示用）。
func EncryptionEnabled() bool { return secretKey.Load() != nil }

// envelope 是加密文件的形状。字段名短以减小体积；enc 是识别标记。
type envelope struct {
	Enc   string `json:"enc"`
	Nonce string `json:"nonce"`
	Data  string `json:"data"`
}

// looksEncrypted 判断 raw 是否为本模块产出的加密信封。
// 只认 enc 字段等于 aes-256-gcm 的对象——明文 auth 文件没有这个键。
func looksEncrypted(raw []byte) bool {
	var probe struct {
		Enc string `json:"enc"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return false
	}
	return probe.Enc == "aes-256-gcm"
}

// encrypt 把明文 auth JSON 加密成信封字节。
func encrypt(plain []byte) ([]byte, error) {
	k := secretKey.Load()
	if k == nil {
		return plain, nil
	}
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, fmt.Errorf("auth encrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth encrypt: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("auth encrypt nonce: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, plain, nil)
	out, err := json.Marshal(envelope{
		Enc:   "aes-256-gcm",
		Nonce: base64.StdEncoding.EncodeToString(nonce),
		Data:  base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return nil, fmt.Errorf("auth encrypt marshal: %w", err)
	}
	return out, nil
}

// mustRead 尽力读文件（读失败返回 nil，供"是不是加密文件"的判断用）。
func mustRead(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return b
}

// scrubPlaintextBak 删除明文 .bak 备份（启用加密后的泄露面）。
//
// 为什么必要：safefile.WriteKeep 每次原子写前都把上一份内容留成 <file>.bak。
// 开启加密时，第一个加密文件的 .bak 正是那份明文——不清理的话 token 仍以明文
// 躺在盘上，加密形同虚设。只有确认 .bak 不是加密信封时才删（已加密的备份保留，
// 它仍是可恢复的上一版）。
func scrubPlaintextBak(path string) {
	bak := safefile.Bak(path)
	b, err := os.ReadFile(bak)
	if err != nil || looksEncrypted(b) {
		return
	}
	if err := os.Remove(bak); err == nil {
		logx.Infof("已删除明文备份 %s（加密迁移）", bak)
	}
}

// maybeDecrypt 若 raw 是加密信封则解密，否则原样返回（明文兼容）。
// 这是 Parse 的第一道处理：所有读取路径因此对加密透明。
func maybeDecrypt(raw []byte) ([]byte, error) {
	if !looksEncrypted(raw) {
		return raw, nil
	}
	k := secretKey.Load()
	if k == nil {
		return nil, errNoSecretKey
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("auth decrypt: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, fmt.Errorf("auth decrypt nonce: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(env.Data)
	if err != nil {
		return nil, fmt.Errorf("auth decrypt data: %w", err)
	}
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, fmt.Errorf("auth decrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth decrypt: %w", err)
	}
	plain, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return nil, errBadSecretKey
	}
	return plain, nil
}
