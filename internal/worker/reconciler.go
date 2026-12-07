package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type ManifestEvent struct {
	ShipmentID  string `json:"shipment_id"`
	CarrierCode string `json:"carrier_code"`
	TotalCents  int64  `json:"total_cents"`
	Attempt     int    `json:"attempt"`
}

type Reconciler struct {
	redis         *redis.Client
	queueKey      string
	settledPrefix string
	flushInterval time.Duration
	batchSize     int
}

func NewReconciler(client *redis.Client, queueKey string, flushInterval time.Duration, batchSize int) *Reconciler {
	return &Reconciler{
		redis:         client,
		queueKey:      queueKey,
		settledPrefix: "settled:",
		flushInterval: flushInterval,
		batchSize:     batchSize,
	}
}

func (r *Reconciler) Enqueue(ctx context.Context, ev ManifestEvent) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return r.redis.RPush(ctx, r.queueKey, raw).Err()
}

func (r *Reconciler) RunCycles(ctx context.Context, cycles int, handler func(ManifestEvent) error) (int, error) {
	ticker := time.NewTicker(r.flushInterval)
	defer ticker.Stop()

	processed := 0
	for i := 0; i < cycles; i++ {
		select {
		case <-ctx.Done():
			return processed, ctx.Err()
		case <-ticker.C:
			n, err := r.drainBatch(ctx, handler)
			processed += n
			if err != nil {
				return processed, err
			}
		}
	}
	return processed, nil
}

func (r *Reconciler) drainBatch(ctx context.Context, handler func(ManifestEvent) error) (int, error) {
	count := 0
	for i := 0; i < r.batchSize; i++ {
		raw, err := r.redis.LPop(ctx, r.queueKey).Bytes()
		if errors.Is(err, redis.Nil) {
			break
		}
		if err != nil {
			return count, err
		}
		var ev ManifestEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			return count, err
		}
		if err := handler(ev); err != nil {
			ev.Attempt++
			if ev.Attempt <= 3 {
				_ = r.Enqueue(ctx, ev)
			}
			continue
		}
		key := fmt.Sprintf("%s%s", r.settledPrefix, ev.ShipmentID)
		if err := r.redis.Set(ctx, key, ev.TotalCents, 30*time.Second).Err(); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}
