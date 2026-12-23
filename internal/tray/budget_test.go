package tray

import (
	"testing"

	"github.com/devlinger/devlinger/internal/budget"
)

func TestLayoutBudget(t *testing.T) { budget.Check(t, 660, 42_600, layoutWorkload()) }
