// Package budget checks allocation budgets in tests. It counts only
// hardware-independent work, so a budget holds on every machine.
package budget

import "testing"

// Check fails t when one run exceeds either budget. Raise a budget only for an
// explained product change.
func Check(t *testing.T, maxAllocs, maxBytes int64, run func()) {
	t.Helper()
	if raceDetector {
		t.Skip("allocation budgets are not meaningful under the race detector")
	}
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			run()
		}
	})
	allocs, bytes := result.AllocsPerOp(), result.AllocedBytesPerOp()
	t.Logf("allocs/op %d, B/op %d (budget %d / %d)", allocs, bytes, maxAllocs, maxBytes)
	if allocs > maxAllocs || bytes > maxBytes {
		t.Error("over budget")
	}
}
