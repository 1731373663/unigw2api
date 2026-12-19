package pool

import (
	"testing"
	"time"

	"unigw2api/internal/auth"
)

// TestPickByUIDForModelRespectsModelAllowed 审核发现 1：粘性命中路径必须与 pick 同口径
// 校验 modelAllowed（enabled_models）。此前 PickByUIDForModel 不查钩子 → 被禁该模型的
// 账号仍被粘性路由选中。
func TestPickByUIDForModelRespectsModelAllowed(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.Add(&auth.Auth{UID: "u2"})
	p.SetModelAllowedHook(func(uid, model string) bool { return uid != "u1" })

	if got := p.PickByUIDForModel("u1", "m1"); got != nil {
		t.Fatalf("PickByUIDForModel should reject model-disallowed account, got %+v", got)
	}
	if got := p.PickByUIDForModel("u2", "m1"); got == nil || got.UID != "u2" {
		t.Fatalf("allowed account should pass, got %+v", got)
	}
	// AvailableUIDsForModelRealm 也要同口径过滤（session ResolveForModel 的可用集）。
	uids := p.AvailableUIDsForModelRealm("m1", "")
	if len(uids) != 1 || uids[0] != "u2" {
		t.Fatalf("AvailableUIDsForModelRealm(m1)=%v want [u2]", uids)
	}
	// model 为空时不受钩子影响（无模型上下文）。
	if got := p.PickByUIDForModel("u1", ""); got == nil {
		t.Fatal("empty model should not consult modelAllowed")
	}
}

// TestHealthyButFullExcludesModelCooled 审核发现 2：model 非空时 6004 模型级冷却号
// 不能被 modelExempt() 兜底成「健康但占满」→ handler 会空等 fullWaitBudget ~90s。
func TestHealthyButFullExcludesModelCooled(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.SetMaxInFlight(1)
	p.Acquire("u1")
	p.CooldownSoftForModel("u1", time.Minute, time.Now().Add(time.Hour), "m1", "6004 model rate limit")

	if p.HealthyButFull("m1", "") {
		t.Fatal("model-cooled account must not count as healthy-but-full for that model")
	}
	// 其他模型上它仍是健康的（只是占满）→ 仍应 true。
	if !p.HealthyButFull("other", "") {
		t.Fatal("other model: account is healthy but full → should be true")
	}
	// 无模型上下文（/healthz 语义）沿用 modelExempt 存在性语义。
	if !p.HealthyButFull("", "") {
		t.Fatal("empty model: modelExempt presence semantics retained")
	}
}

// TestBlockModelBackoffHitsSurvivePrune 审核发现 3：11102 的 Hits 不随
// pruneExpiredModelCooldowns 的 delete 丢失 → 指数退避能升级（6h→12h→24h）。
func TestBlockModelBackoffHitsSurvivePrune(t *testing.T) {
	withNoPickGap(t)
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.BlockModelBackoff("u1", "m", "11102 model not available")

	// 模拟 TTL 到期：把 Until 置为过去，然后触发 pick 的惰性 prune。
	p.mu.Lock()
	e := p.byUID["u1"]
	e.modelCooldowns["m"] = modelCooldown{Until: time.Now().Add(-time.Second), Reason: "11102 model not available", Hits: 1}
	p.mu.Unlock()
	_ = p.Pick("other")
	p.mu.RLock()
	_, still := p.byUID["u1"].modelCooldowns["m"]
	p.mu.RUnlock()
	if still {
		t.Fatal("precondition: expired model cooldown should be pruned")
	}

	p.BlockModelBackoff("u1", "m", "11102 model not available")
	p.mu.RLock()
	mc := p.byUID["u1"].modelCooldowns["m"]
	p.mu.RUnlock()
	if mc.Hits != 2 {
		t.Errorf("hits after re-block=%d want 2 (must survive prune)", mc.Hits)
	}
	if d := time.Until(mc.Until); d < 11*time.Hour || d > 13*time.Hour {
		t.Errorf("ttl after re-block=%v want ~12h (exponential backoff)", d)
	}

	// 成功清除后，退避累计也清零（再撞回到 6h 基数）。
	p.BlockModelClear("u1", "m")
	p.BlockModelBackoff("u1", "m", "11102 model not available")
	p.mu.RLock()
	mc = p.byUID["u1"].modelCooldowns["m"]
	p.mu.RUnlock()
	if mc.Hits != 1 {
		t.Errorf("hits after clear=%d want 1", mc.Hits)
	}
}

// TestStatusBreakerOnlyCoolKind 审核发现 4：仅熔断生效时 CoolKind 不得误报 hard_credit。
func TestStatusBreakerOnlyCoolKind(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1"})
	p.SetBreaker(1, time.Hour, 6*time.Hour)
	p.NoteError("u1")
	st, _ := p.Status("u1")
	if !st.Cooling {
		t.Fatal("breaker should make account cooling")
	}
	if st.CoolKind != "breaker" {
		t.Errorf("CoolKind=%q want breaker", st.CoolKind)
	}
	if st.Reason != breakerReason {
		t.Errorf("Reason=%q want %q", st.Reason, breakerReason)
	}
	// 账号级 until 生效时仍按 coolKind 报（既有语义）。
	p2 := New("")
	p2.Add(&auth.Auth{UID: "u1"})
	p2.Cooldown("u1", CoolSoft, time.Hour, "429 rate limit")
	if st2, _ := p2.Status("u1"); st2.CoolKind != "soft_rate" || st2.Reason != "429 rate limit" {
		t.Errorf("until-cooling kind=%q reason=%q want soft_rate/429 rate limit", st2.CoolKind, st2.Reason)
	}
}

// TestNoteModelCostSetsDirtyAfterFlush 审核发现 6：NoteModelCost 必须置 dirty——
// 此前 Flush 已消费掉 NoteSuccess 的 dirty 后，扣减不落盘、重启回退。
func TestNoteModelCostSetsDirtyAfterFlush(t *testing.T) {
	dir := t.TempDir()
	fp := stateFilePath(t, dir)
	p := New(fp)
	p.Add(&auth.Auth{UID: "u1"})
	p.SetCredits("u1", 100)
	p.Flush() // 消费 dirty：credits=100 已落盘
	p.NoteModelCost("u1", "m", 10, 1000)
	p.Flush() // dirty 必须由 NoteModelCost 重新置位，否则这里不写盘
	p2 := New(fp)
	p2.Add(&auth.Auth{UID: "u1"})
	st, _ := p2.Status("u1")
	if st.Credits != 90 {
		t.Errorf("credits after reload=%d want 90 (NoteModelCost must mark dirty)", st.Credits)
	}
}
