// Adapted from Alma turns/compact_gate_test.go and compaction_test.go.
// Copyright (c) 2025-2026 yetone. MIT, see THIRD_PARTY_LICENSES.md.
package harness

import "testing"

func TestMidTurnCompactionConvergenceCircuitBreaker(t *testing.T) {
	// Given a 200K chat where the first summary cannot reduce measured usage.
	ol := 8000.0
	gate := gateFor(t, "{}", 200000, &ol)
	budget := stepBudget{last: 2, verify: true}
	// When the next request still reaches the trigger, including during cooldown.
	for i, used := range []int{165000, 165500, 167000, 184000} {
		if budget.due(gate, 3+i, gate.decide(usageOf(used, 0, 0), nil)) {
			t.Fatal("repeated ineffective summary")
		}
	}
	// Then normal growth re-arms compaction at the upstream 10 percent margin.
	if !budget.due(gate, 7, gate.decide(usageOf(185000, 0, 0), nil)) {
		t.Fatal("no recovery after further growth")
	}
}
