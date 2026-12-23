package monitor

import (
	"testing"

	"github.com/devlinger/devlinger/internal/budget"
)

func TestDiscoveryBudget(t *testing.T) {
	proc, containers := controlledProc(t), controlledContainers()
	budget.Check(t, 15_200, 1_400_000, func() { mustScan(t, proc, containers) })
}
