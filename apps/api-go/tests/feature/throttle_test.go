package feature_test

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"app/support/api"
	"app/tests"
)

// Requests that arrive together are counted as they would be one after another: only as
// many pass as the limit has room for.
func Test_a_limit_holds_for_requests_that_arrive_together(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	const limit, asked = 3, 32
	for round := range 200 {
		var passed atomic.Int64
		var together sync.WaitGroup
		start := make(chan struct{})
		for range asked {
			together.Go(func() {
				<-start
				refused, _, err := api.Attempt(ctx, "together:"+strconv.Itoa(round), api.PerMinute(limit, "test", nil))
				if err != nil {
					t.Error(err)
				} else if !refused {
					passed.Add(1)
				}
			})
		}
		close(start)
		together.Wait()
		if got := passed.Load(); got != limit {
			t.Fatalf("round %d: %d of %d passed a limit of %d", round, got, asked, limit)
		}
	}
}
