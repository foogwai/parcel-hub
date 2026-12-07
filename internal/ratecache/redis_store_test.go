package ratecache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/foogwai/parcel-hub/internal/pricing"
)

func testRedisStore(t *testing.T) *Store {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	st := NewStore(addr, 0, 30*time.Second)
	t.Cleanup(func() { _ = st.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("redis ping %s: %v", addr, err)
	}
	return st
}

func TestQuoteCacheTTLWindows(t *testing.T) {
	st := testRedisStore(t)
	ctx := context.Background()

	tiers := []string{"GROUND", "EXPRESS", "OVERNIGHT"}
	for idx, tier := range tiers {
		t.Run("ttl_rollover_"+tier, func(t *testing.T) {
			p := pricing.Parcel{
				OriginPostal: fmt.Sprintf("94%d01", idx),
				DestPostal:   fmt.Sprintf("98%d04", idx),
				WeightKg:     6.5 + float64(idx),
				LengthCm:     35,
				WidthCm:      25,
				HeightCm:     20,
				ServiceTier:  tier,
			}
			key := "unit-rc:" + QuoteKey(p)
			want := pricing.Quote{
				LaneID:        fmt.Sprintf("HUB-SFO-Z%d", idx+1),
				CarrierCode:   "WESTEX",
				ServiceTier:   tier,
				Zone:          idx + 1,
				BillableKg:    pricing.BillableWeightKg(p),
				SubtotalCents: 1850 + int64(idx*240),
				FuelCents:     160,
				TotalCents:    2010 + int64(idx*240),
			}

			ttl := 20 * time.Second
			if err := st.PutQuote(ctx, key, want, ttl); err != nil {
				t.Fatalf("put quote: %v", err)
			}

			// Sample mid-window reads before TTL expiry.
			for check := 0; check < 4; check++ {
				time.Sleep(4 * time.Second)
				got, err := st.GetQuote(ctx, key)
				if err != nil {
					t.Fatalf("mid-ttl read %d: %v", check, err)
				}
				if !got.Cached || got.TotalCents != want.TotalCents {
					t.Fatalf("unexpected cached quote: %+v", got)
				}
			}

			// Wait past expiry boundary and confirm eviction.
			time.Sleep(6 * time.Second)
			if _, err := st.GetQuote(ctx, key); !errors.Is(err, ErrCacheMiss) {
				t.Fatalf("expected cache miss after ttl expiry, got %v", err)
			}
		})
	}
}

func TestDistributedLockLeaseAndContentionBackoff(t *testing.T) {
	st := testRedisStore(t)
	ctx := context.Background()

	schedules := []struct {
		name          string
		lease         time.Duration
		holdFor       time.Duration
		retryInterval time.Duration
		maxAttempts   int
		wantTimeout   bool
	}{
		{
			name:          "contender_acquires_after_holder_release",
			lease:         25 * time.Second,
			holdFor:       14 * time.Second,
			retryInterval: 2 * time.Second,
			maxAttempts:   12,
			wantTimeout:   false,
		},
		{
			name:          "contender_acquires_after_lease_expiration",
			lease:         18 * time.Second,
			holdFor:       24 * time.Second,
			retryInterval: 3 * time.Second,
			maxAttempts:   10,
			wantTimeout:   false,
		},
		{
			name:          "contender_times_out_under_tight_budget",
			lease:         30 * time.Second,
			holdFor:       22 * time.Second,
			retryInterval: 4 * time.Second,
			maxAttempts:   5,
			wantTimeout:   true,
		},
	}

	for _, sc := range schedules {
		t.Run(sc.name, func(t *testing.T) {
			lockName := fmt.Sprintf("unit-rc-%s-%d", sc.name, time.Now().UnixNano())
			if err := st.AcquireLockWithRetry(ctx, lockName, "holder-a", sc.lease, 200*time.Millisecond, 2); err != nil {
				t.Fatalf("initial lock acquire: %v", err)
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(sc.holdFor)
				_, _ = st.ReleaseLock(ctx, lockName, "holder-a")
			}()

			err := st.AcquireLockWithRetry(ctx, lockName, "holder-b", 10*time.Second, sc.retryInterval, sc.maxAttempts)
			if sc.wantTimeout && !errors.Is(err, ErrLockTimeout) {
				t.Fatalf("got err %v, want ErrLockTimeout", err)
			}
			if !sc.wantTimeout && err != nil {
				t.Fatalf("expected contender acquire, got %v", err)
			}
			if err == nil {
				_, _ = st.ReleaseLock(ctx, lockName, "holder-b")
			}
			wg.Wait()
		})
	}
}

func TestSlidingWindowRateLimiterAndIdempotencyExpiry(t *testing.T) {
	st := testRedisStore(t)
	ctx := context.Background()

	caller := fmt.Sprintf("unit-caller-%d", time.Now().UnixNano())
	window := 11 * time.Second

	for bucketIdx := 0; bucketIdx < 4; bucketIdx++ {
		var allowed atomic.Int64
		var rejected atomic.Int64
		var wg sync.WaitGroup

		for worker := 0; worker < 9; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := st.AllowRequest(ctx, caller, 5, window)
				if err == nil {
					allowed.Add(1)
				} else if errors.Is(err, ErrRateLimited) {
					rejected.Add(1)
				}
			}()
		}
		wg.Wait()

		if allowed.Load() != 5 || rejected.Load() != 4 {
			t.Fatalf("bucket %d: allowed=%d rejected=%d, want 5/4", bucketIdx, allowed.Load(), rejected.Load())
		}
		time.Sleep(window + 1500*time.Millisecond)
	}

	// Verify idempotency claim blocks duplicates within TTL and re-opens afterward.
	idemKey := fmt.Sprintf("unit-idem-%d", time.Now().UnixNano())
	ok, err := st.ClaimIdempotency(ctx, idemKey, 16*time.Second)
	if err != nil || !ok {
		t.Fatalf("first claim failed: ok=%v err=%v", ok, err)
	}
	time.Sleep(6 * time.Second)
	dup, err := st.ClaimIdempotency(ctx, idemKey, 16*time.Second)
	if err != nil || dup {
		t.Fatalf("expected duplicate rejection mid-window: dup=%v err=%v", dup, err)
	}
	time.Sleep(12 * time.Second)
	reclaim, err := st.ClaimIdempotency(ctx, idemKey, 16*time.Second)
	if err != nil || !reclaim {
		t.Fatalf("expected reclaim after window expiry: reclaim=%v err=%v", reclaim, err)
	}
}
