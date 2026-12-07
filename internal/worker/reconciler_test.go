package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func testWorkerRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	c := redis.NewClient(&redis.Options{Addr: addr, DB: 0})
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("redis ping: %v", err)
	}
	return c
}

func TestManifestReconcilerBatchAndRetryCycles(t *testing.T) {
	rc := testWorkerRedis(t)
	ctx := context.Background()
	queueKey := fmt.Sprintf("unit-wk:manifest:%d", time.Now().UnixNano())

	rec := NewReconciler(rc, queueKey, 4*time.Second, 3)

	for i := 0; i < 12; i++ {
		err := rec.Enqueue(ctx, ManifestEvent{
			ShipmentID:  fmt.Sprintf("unit-shp-%02d", i),
			CarrierCode: "WESTEX",
			TotalCents:  int64(1400 + i*75),
		})
		if err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	var transientFails atomic.Int32
	settled, err := rec.RunCycles(ctx, 8, func(ev ManifestEvent) error {
		if ev.ShipmentID == "unit-shp-03" && ev.Attempt < 2 {
			transientFails.Add(1)
			return errors.New("carrier ack timeout")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("run cycles: %v", err)
	}
	if settled != 12 {
		t.Fatalf("settled = %d, want 12", settled)
	}
	if transientFails.Load() != 2 {
		t.Fatalf("transient retries = %d, want 2", transientFails.Load())
	}
}
