package scheduler

import (
	"testing"
	"time"

	"unigw2api/internal/auth"
	"unigw2api/internal/pool"
	"unigw2api/internal/upstream"
)

// TestCheckinAllRefreshSuccessClearsSessionDead 审核发现 7：CheckinAll 的预刷新成功
// 分支必须调 ClearSessionDead（与 RunKeepaliveNow 同口径）。修复前只有 keepalive 清，
// 12153 失败与刷新成功交替会把 sessionDeadFails 累到阈值误禁用。
func TestCheckinAllRefreshSuccessClearsSessionDead(t *testing.T) {
	stub := &checkinStub{checkinBody: `{"code":0,"msg":"ok","data":{}}`, resourceRemain: 100}
	srv := stub.server()
	defer srv.Close()
	p := pool.New("")
	// 5 分钟后过期 → 落在 checkinRefreshSkew(10min) 内 → 触发预刷新。
	a := &auth.Auth{UID: "u1", AccessToken: "old", RefreshToken: "rt",
		ExpiresAt: time.Now().Add(5 * time.Minute).Unix()}
	p.Add(a)

	// 先累计 2 次 12153（阈值 3，还未禁用）。
	p.NoteSessionDead("u1")
	p.NoteSessionDead("u1")
	if st, _ := p.Status("u1"); st.Disabled {
		t.Fatalf("precondition: 2 次 12153 不应禁用: %+v", st)
	}

	up := &upstream.Client{HTTP: srv.Client(), ChatBaseCN: srv.URL, BillingBaseCN: srv.URL}
	s := New(Config{Pool: p, Upstream: up})
	if _, err := s.CheckinAll(); err != nil {
		t.Fatalf("CheckinAll err=%v", err)
	}
	if stub.refreshCalls.Load() != 1 {
		t.Fatalf("refresh calls=%d want 1", stub.refreshCalls.Load())
	}

	// 刷新成功清计数 → 再记 1 次 12153 只到 1，不足以禁用（未修则 2+1=3 → Disabled）。
	p.NoteSessionDead("u1")
	if st, _ := p.Status("u1"); st.Disabled {
		t.Fatalf("refresh 成功应清 sessionDeadFails（再 1 次 12153 不应达阈禁用）: %+v", st)
	}
}
