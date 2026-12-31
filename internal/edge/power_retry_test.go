package edge

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPowerSwitchRetryBackoff(t *testing.T) {
	failure := errors.New("device did not answer")
	for _, tc := range []struct {
		name     string
		succeed  int
		attempts int
		delays   []time.Duration
	}{
		{"first", 1, 1, nil},
		{"second", 2, 2, []time.Duration{2 * time.Second}},
		{"third", 3, 3, []time.Duration{2 * time.Second, 4 * time.Second}},
		{"never", 0, 3, []time.Duration{2 * time.Second, 4 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			var delays []time.Duration
			err := retryPowerSwitch(context.Background(), func() error {
				attempts++
				if attempts == tc.succeed {
					return nil
				}
				return failure
			}, func(_ context.Context, delay time.Duration) error {
				delays = append(delays, delay)
				return nil
			})
			if attempts != tc.attempts || !reflect.DeepEqual(delays, tc.delays) {
				t.Fatalf("attempts=%d delays=%v", attempts, delays)
			}
			if tc.succeed == 0 && !errors.Is(err, failure) || tc.succeed != 0 && err != nil {
				t.Fatalf("unexpected outcome: %v", err)
			}
		})
	}
}

func TestPowerSwitchRetryCancellation(t *testing.T) {
	failure := errors.New("device did not answer")
	for _, before := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		attempts := 0
		if before {
			cancel()
		}
		err := retryPowerSwitch(ctx, func() error {
			attempts++
			cancel()
			return failure
		}, waitPowerRetry)
		cancel()
		want := 1
		if before {
			want = 0
		}
		if !errors.Is(err, context.Canceled) || attempts != want {
			t.Fatalf("before=%v attempts=%d error=%v", before, attempts, err)
		}
	}
	// Cancel while waiting rather than while invoking the device.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := 0
	waits := 0
	err := retryPowerSwitch(ctx, func() error {
		attempts++
		return failure
	}, func(ctx context.Context, delay time.Duration) error {
		waits++
		cancel()
		return waitPowerRetry(ctx, delay)
	})
	if !errors.Is(err, context.Canceled) || attempts != 1 || waits != 1 {
		t.Fatalf("cancel in wait: attempts=%d waits=%d error=%v", attempts, waits, err)
	}
}

func TestPowerRetryWaitRespectsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- waitPowerRetry(ctx, time.Hour) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unexpected wait result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("retry wait ignored expired context")
	}
	if err := waitPowerRetry(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
}
