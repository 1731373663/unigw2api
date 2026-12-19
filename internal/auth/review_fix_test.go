package auth

import (
	"sync"
	"testing"
)

// TestBackfillRealmConcurrentWithRealm 审核发现 8：BackfillRealm 写 a.realm 与
// Realm() 热路径读曾无锁并发（data race）。修复后 BackfillRealm 持 a.mu 写、
// Realm() 持 RLock 读——并发调用不得发生数据竞争（-race 可验），且最终值稳定。
func TestBackfillRealmConcurrentWithRealm(t *testing.T) {
	a := &Auth{UID: "u1", Domain: "www.workbuddy.ai"}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_ = a.Realm()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 1000; j++ {
			a.BackfillRealm()
			_ = a.RealmStored()
		}
	}()
	wg.Wait()
	if got := a.Realm(); got != "global" {
		t.Fatalf("Realm()=%q want global after backfill", got)
	}
}
