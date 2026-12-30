package staffapi

import (
	"sync"
	"testing"
	"time"

	"hms/internal/hotel"
)

func TestOverdueThrottleConcurrentAndExpires(t *testing.T) {
	var throttle overdueThrottle
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	first := &hotel.Hotel{}
	second := &hotel.Hotel{}
	const polls = 100
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan bool, polls)
	for i := 0; i < polls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- throttle.allow(first, now)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	admitted := 0
	for ok := range results {
		if ok {
			admitted++
		}
	}
	if admitted != 1 {
		t.Fatalf("admitted %d concurrent checks, want 1", admitted)
	}
	if !throttle.allow(second, now) || throttle.allow(first, now.Add(59*time.Second)) {
		t.Fatal("hotel isolation or minute throttle failed")
	}
	if !throttle.allow(second, now.Add(time.Minute)) {
		t.Fatal("next minute was refused")
	}
	if _, retained := throttle.last[first]; retained || len(throttle.last) != 1 {
		t.Fatalf("idle hotel retained: %d entries", len(throttle.last))
	}
	if !throttle.allow(first, now.Add(time.Minute)) {
		t.Fatal("previously idle hotel should check again")
	}
}
