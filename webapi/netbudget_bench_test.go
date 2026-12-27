package webapi

import "testing"

// Model independent pages admitting and finishing bodyless requests.
func BenchmarkNetRequestAdmission(b *testing.B) {
	b.RunParallel(func(pb *testing.PB) {
		budget := newNetBudget()
		for pb.Next() {
			ticket := &netTicket{b: budget, host: "https://example.test", need: netMinReserve}
			budget.mu.Lock()
			budget.queue = append(budget.queue, ticket)
			start, fail, _ := budget.pumpLocked(false)
			budget.mu.Unlock()
			if len(start) != 1 || len(fail) != 0 {
				b.Error("request not admitted")
				return
			}
			if err := ticket.finish(nil); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
