package ratecache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/foogwai/parcel-hub/internal/pricing"
	"github.com/redis/go-redis/v9"
)

var (
	ErrCacheMiss   = errors.New("quote not in cache")
	ErrLockTimeout = errors.New("timed out acquiring quote lock")
	ErrRateLimited = errors.New("caller exceeded sliding window rate limit")
)

type Store struct {
	client *redis.Client
}

func NewStore(addr string, db int, idleTimeout time.Duration) *Store {
	c := redis.NewClient(&redis.Options{
		Addr:            addr,
		DB:              db,
		ConnMaxIdleTime: idleTimeout,
		DialTimeout:     3 * time.Second,
		ReadTimeout:     2 * time.Second,
		WriteTimeout:    2 * time.Second,
	})
	return &Store{client: c}
}

func (s *Store) Client() *redis.Client {
	return s.client
}

func (s *Store) Ping(ctx context.Context) error {
	return s.client.Ping(ctx).Err()
}

func (s *Store) Close() error {
	return s.client.Close()
}

func QuoteKey(p pricing.Parcel) string {
	return fmt.Sprintf(
		"quote:%s:%s:%s:%.1f:%.0fx%.0fx%.0f:%t",
		pricing.NormalizePrefix(p.OriginPostal),
		pricing.NormalizePrefix(p.DestPostal),
		p.ServiceTier,
		pricing.BillableWeightKg(p),
		p.LengthCm,
		p.WidthCm,
		p.HeightCm,
		p.Residential,
	)
}

func (s *Store) GetQuote(ctx context.Context, key string) (pricing.Quote, error) {
	raw, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return pricing.Quote{}, ErrCacheMiss
	}
	if err != nil {
		return pricing.Quote{}, err
	}
	var q pricing.Quote
	if err := json.Unmarshal(raw, &q); err != nil {
		return pricing.Quote{}, err
	}
	q.Cached = true
	return q, nil
}

func (s *Store) PutQuote(ctx context.Context, key string, q pricing.Quote, ttl time.Duration) error {
	q.Cached = false
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, key, raw, ttl).Err()
}

func (s *Store) AcquireLockWithRetry(ctx context.Context, name, token string, lease, retryInterval time.Duration, maxAttempts int) error {
	lockKey := "lock:" + name
	for attempt := 0; attempt < maxAttempts; attempt++ {
		ok, err := s.client.SetNX(ctx, lockKey, token, lease).Result()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryInterval):
		}
	}
	return ErrLockTimeout
}

func (s *Store) ReleaseLock(ctx context.Context, name, token string) (bool, error) {
	const lua = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0`
	res, err := s.client.Eval(ctx, lua, []string{"lock:" + name}, token).Int64()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func (s *Store) AllowRequest(ctx context.Context, caller string, limit int64, window time.Duration) error {
	now := time.Now()
	bucket := now.UnixMilli() / window.Milliseconds()
	key := fmt.Sprintf("rl:%s:%d", caller, bucket)
	pipe := s.client.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.PExpire(ctx, key, window*2)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	if incr.Val() > limit {
		return ErrRateLimited
	}
	return nil
}

func (s *Store) ClaimIdempotency(ctx context.Context, shipmentKey string, ttl time.Duration) (bool, error) {
	return s.client.SetNX(ctx, "idem:"+shipmentKey, "claimed", ttl).Result()
}
