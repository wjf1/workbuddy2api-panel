package panel

import (
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/testenv"
)

// TestMain 接入 testenv 禁网沙箱：panel 的登录 / 批量纳管 / 一键签到等测试会构造
// 指向 workbuddy.ai / codebuddy.cn 的请求（httptest 假上游）。沙箱保证只打本机。
// 前端 DOM 门禁测试（TestIndexHTMLUniqueIDs 等）与 node --check 不走网络，不受影响。
func TestMain(m *testing.M) { testenv.Main(m.Run) }
