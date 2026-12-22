package monitor

import "testing"

// TestDiscoveryBudget is the checked-in performance baseline. It counts only
// hardware-independent work, so it produces the same result on any machine:
// a US$ 200 laptop and a US$ 40,000 workstation enforce identical budgets.
// The fixture is built outside the measured closure so its construction cost
// never leaks into the per-operation numbers. Raise the budgets only for an
// explained product change.
func TestDiscoveryBudget(t *testing.T) {
	if raceDetector {
		t.Skip("allocation budgets are not meaningful under the race detector")
	}
	proc, containers := controlledProc(t), controlledContainers()
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			mustScan(t, proc, containers)
		}
	})
	const maxAllocs, maxBytes = 15_200, 1_400_000
	if got := result.AllocsPerOp(); got > maxAllocs {
		t.Fatalf("discovery allocs/op %d exceeds budget %d", got, maxAllocs)
	}
	if got := result.AllocedBytesPerOp(); got > maxBytes {
		t.Fatalf("discovery B/op %d exceeds budget %d", got, maxBytes)
	}
	t.Logf("discovery allocs/op %d, B/op %d (budget %d / %d)",
		result.AllocsPerOp(), result.AllocedBytesPerOp(), maxAllocs, maxBytes)
}
