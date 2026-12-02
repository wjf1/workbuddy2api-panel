// Package testenv 是测试沙箱：让 go test 永远不碰真实网络。
//
// 为什么要这个包（参照 yetone/magpie 的 internal/testenv，但只取本仓库需要的部分）：
// 本仓库 136 个测试文件里出现 copilot.tencent.com / workbuddy.ai / codebuddy.cn 等
// 真实域名 30 余处——绝大多数只是作为 httptest 假上游的 URL 字符串，但没有任何
// 机制保证某次重构后不会真的发出去。一旦真的发出去：测试结果依赖外网、CI 偶发红、
// 更糟的是用测试凭据打真实风控接口。
//
// 用法：在包的 TestMain 里调 testenv.Main(m.Run)。
//
//	func TestMain(m *testing.M) { testenv.Main(m.Run) }
//
// 之后 http.DefaultTransport / http.DefaultClient 只能连本机（127.0.0.0/8、::1）；
// 其它目标在 DNS 解析之前就被拒绝，错误信息带 [testenv] 前缀便于定位。
//
// 本仓库的数据目录全部来自 config（auth_dir / state_file 等），不读 HOME / APPDATA，
// 所以不像 magpie 那样重定向用户目录；各测试自己用 t.TempDir() 即可。
package testenv

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
)

// ErrOffline 是测试试图访问非本机地址时返回的错误。
var ErrOffline = errors.New("[testenv] 测试试图访问非本机地址，已拦截；如确需外网请显式跳过沙箱")

// Main 包装 go test 的入口：先装上禁网守卫，再跑测试，最后恢复。
// 用法：func TestMain(m *testing.M) { testenv.Main(m.Run) }。
func Main(run func() int) {
	restore := Offline()
	code := run()
	restore()
	os.Exit(code)
}

// Offline 把 http.DefaultTransport 与 http.DefaultClient 替换为只允许本机的版本，
// 返回恢复函数。直接调用（不经 Main）时必须 defer restore()。
func Offline() (restore func()) {
	oldTransport := http.DefaultTransport
	oldClient := http.DefaultClient

	guarded := &http.Transport{
		DialContext:         offlineDial,
		Proxy:               nil, // 显式不走系统代理：否则 ProxyFromEnvironment 会绕过 DialContext
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     0,
	}
	http.DefaultTransport = guarded
	http.DefaultClient = &http.Client{Transport: guarded}

	return func() {
		http.DefaultTransport = oldTransport
		http.DefaultClient = oldClient
		guarded.CloseIdleConnections()
	}
}

// offlineDial 在 DNS 解析之前判断目标是否本机；不是就直接拒绝，不做任何网络 IO。
func offlineDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: 地址 %q 无法解析: %v", ErrOffline, addr, err)
	}
	if !isLoopback(host) {
		return nil, fmt.Errorf("%w: %s", ErrOffline, addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// isLoopback 判断主机名是否指向本机。只认字面 loopback 地址与 localhost，
// 不做 DNS 解析（解析本身就是一次网络 IO）。
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// IsOfflineErr 判断 err 是否由沙箱拦截产生（测试里用来区分"被拦"和"真的失败"）。
func IsOfflineErr(err error) bool { return errors.Is(err, ErrOffline) }
