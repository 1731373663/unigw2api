package pricing

import (
	"path/filepath"
	"sync"
	"testing"
)

// TestSaveConcurrentWithSet 验证 Save 与 Set/Delete 并发时不再读写同一个 map。
func TestSaveConcurrentWithSet(t *testing.T) {
	tb := New(filepath.Join(t.TempDir(), "pricing.json"))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				tb.Set("m", ModelPrice{MissInput: 1, Output: 2})
				if j%3 == 0 {
					tb.Delete("m")
				}
				_ = tb.Save()
			}
		}(i)
	}
	wg.Wait()
}
