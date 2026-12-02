package upstream

import (
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/testenv"
)

// TestMain 接入 testenv 禁网沙箱：本包是唯一直接构造对腾讯上游请求的地方，
// 31 个测试文件里大量出现 copilot.tencent.com / codebuddy.cn 等真实域名
// （作为 httptest 假上游的 URL 字符串）。沙箱保证它们只能打到本机——
// 任何一次重构让请求真的发出去，测试会立刻带 [testenv] 前缀变红，
// 而不是用假凭据去碰真实风控接口。
func TestMain(m *testing.M) { testenv.Main(m.Run) }
