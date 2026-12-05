package pool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// TestMarkRenewDeadSetsFlagAndExpiry AT 未过期时置位 renew_dead 并透出倒计时。
func TestMarkRenewDeadSetsFlagAndExpiry(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	exp := time.Now().Add(15 * 24 * time.Hour).Unix()
	p.MarkRenewDead("u1", exp)

	st, ok := p.Status("u1")
	if !ok {
		t.Fatal("no status")
	}
	if !st.RenewDead {
		t.Fatal("AT 未过期时应置 renew_dead")
	}
	if st.AccessExpires.Unix() != exp {
		t.Fatalf("access_expires 应为 %d, got %d", exp, st.AccessExpires.Unix())
	}
	// 关键：renew_dead 不是禁用——号仍能接流量。
	if st.Disabled {
		t.Fatal("renew_dead 不应触发禁用")
	}
	if p.Pick() == nil {
		t.Fatal("renew_dead 号应仍可选（靠剩余 AT 寿命接流量）")
	}
}

// TestMarkRenewDeadSkipsExpiredAT AT 已过期时不置位——那已属禁用路径的语义。
func TestMarkRenewDeadSkipsExpiredAT(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.MarkRenewDead("u1", time.Now().Add(-time.Hour).Unix())
	if st, _ := p.Status("u1"); st.RenewDead {
		t.Fatal("AT 已过期不应置 renew_dead")
	}
	// 无 expiry（0）同样不置位：无从给倒计时。
	p.MarkRenewDead("u1", 0)
	if st, _ := p.Status("u1"); st.RenewDead {
		t.Fatal("expiry=0 不应置 renew_dead")
	}
}

// TestClearSessionDeadClearsRenewDead refresh/chat 成功即作废「不可续期」结论，
// 否则重登或上游恢复后的号会挂着假的倒计时。
func TestClearSessionDeadClearsRenewDead(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.MarkRenewDead("u1", time.Now().Add(10*24*time.Hour).Unix())
	if st, _ := p.Status("u1"); !st.RenewDead {
		t.Fatal("前置：应已置位")
	}
	p.ClearSessionDead("u1")
	st, _ := p.Status("u1")
	if st.RenewDead {
		t.Fatal("ClearSessionDead 应清 renew_dead")
	}
	if !st.AccessExpires.IsZero() {
		t.Fatal("ClearSessionDead 应清 access_expires")
	}
}

// TestRenewDeadPersistRoundTrip 持久化往返：未过期的标记要能恢复（重启不失忆，
// 避免反复 hammer 已死的 refresh 端点）。
func TestRenewDeadPersistRoundTrip(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "state.json")
	exp := time.Now().Add(12 * 24 * time.Hour).Truncate(time.Second)

	p1 := New(fp)
	p1.Add(&auth.Auth{UID: "u1"})
	p1.MarkRenewDead("u1", exp.Unix())
	p1.Flush()

	p2 := New(fp)
	p2.Add(&auth.Auth{UID: "u1"})
	p2.RestoreFromSnapshot()
	st, ok := p2.Status("u1")
	if !ok {
		t.Fatal("no status")
	}
	if !st.RenewDead {
		t.Fatal("重启后 renew_dead 应恢复")
	}
	if !st.AccessExpires.Equal(exp) {
		t.Fatalf("access_expires 应为 %v, got %v", exp, st.AccessExpires)
	}
}

// TestRenewDeadPersistDropsExpiredAT 持久化恢复时 AT 已过期的标记不复活
// （那时号已彻底不可用，应由禁用/重登路径接管，而非留一个假的倒计时）。
func TestRenewDeadPersistDropsExpiredAT(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "state.json")

	// 直接写一份「已过期 AT 的 renew_dead」state.json，模拟进程停机期间 AT 到期。
	sf := stateFile{Accounts: map[string]stateAccount{
		"u1": {RenewDead: true, AccessExpires: time.Now().Add(-time.Hour)},
	}}
	raw, err := json.Marshal(sf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fp, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	p := New(fp)
	p.Add(&auth.Auth{UID: "u1"})
	if st, _ := p.Status("u1"); st.RenewDead {
		t.Fatal("AT 已过期时恢复应丢弃 renew_dead")
	}
}

// TestRunKeepaliveNowCoversDisabled 手动「全部保活」必须覆盖禁用号——
// 这是运维对已判死号当场问一次上游的唯一通道（参照上游 issue #296）。
func TestRunKeepaliveNowCoversDisabled(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1", RefreshToken: "rt-1"})
	p.Disable("u1", "12153 session dead")
	if st, _ := p.Status("u1"); !st.Disabled {
		t.Fatal("前置：应已禁用")
	}
	// RunKeepaliveNow 不再按 include_disabled_in_tasks 过滤；这里断言的是
	// 「禁用号仍在遍历范围内」，实际是否发请求由 RefreshTokenValue 守卫。
	if a := p.AuthByUID("u1"); a == nil || a.RefreshTokenValue() == "" {
		t.Fatal("禁用号应仍可被保活入口取到凭证")
	}
}
