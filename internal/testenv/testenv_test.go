package testenv

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestOfflineBlocksExternal 钉死：装上沙箱后，非本机地址在 DNS 前被拦，错误带 ErrOffline。
// 用一个不可能存在的外网域名（.invalid 是 RFC 2606 保留 TLD，保证解析必败且不会撞到真站）。
func TestOfflineBlocksExternal(t *testing.T) {
	restore := Offline()
	defer restore()

	_, err := http.Get("http://testenv-probe.invalid/v1/models")
	if !IsOfflineErr(err) {
		t.Fatalf("外网地址应被沙箱拦截并返回 ErrOffline，得 %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "[testenv]") {
		t.Errorf("错误信息应带 [testenv] 前缀，得 %v", err)
	}
}

// TestOfflineAllowsLoopback 钉死：httptest 的本机地址不受影响——这是沙箱不能破坏的前提。
func TestOfflineAllowsLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	restore := Offline()
	defer restore()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("本机 httptest 地址不应被拦截: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("本机请求应 200，得 %d", resp.StatusCode)
	}
}

// TestOfflineRejectsLiteralPublicIP 钉死：字面公网 IP 也被拦（不走 DNS 的路径）。
func TestOfflineRejectsLiteralPublicIP(t *testing.T) {
	restore := Offline()
	defer restore()

	// 1.1.1.1 / 8.8.8.8 是真实公网 DNS，这里必须在 dial 前就被拦住，不能有任何包发出。
	for _, addr := range []string{"http://1.1.1.1/", "http://8.8.8.8/", "http://[2001:db8::1]/"} {
		if _, err := http.Get(addr); !IsOfflineErr(err) {
			t.Errorf("%s 应被拦截，得 %v", addr, err)
		}
	}
}

// TestOfflineRestore 钉死：restore 之后 DefaultTransport 回到原对象，沙箱可反复装卸。
func TestOfflineRestore(t *testing.T) {
	before := http.DefaultTransport
	restore := Offline()
	if http.DefaultTransport == before {
		t.Fatal("Offline 后 DefaultTransport 应已替换")
	}
	restore()
	if http.DefaultTransport != before {
		t.Error("restore 后 DefaultTransport 应回到原对象")
	}
}

// TestOfflineHonorsLocalhostName 钉死 localhost 主机名放行（不依赖 DNS 解析）。
func TestOfflineHonorsLocalhostName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	// httptest 监听 127.0.0.1:port；换成 localhost 主机名打同一端口，应放行。
	url := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	restore := Offline()
	defer restore()

	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("localhost 不应被拦截: %v", err)
	}
	resp.Body.Close()
}
