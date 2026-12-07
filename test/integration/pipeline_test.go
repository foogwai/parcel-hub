//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/foogwai/parcel-hub/internal/api"
	"github.com/foogwai/parcel-hub/internal/config"
	"github.com/foogwai/parcel-hub/internal/hubstore"
	"github.com/foogwai/parcel-hub/internal/pricing"
	"github.com/foogwai/parcel-hub/internal/ratecache"
	"github.com/foogwai/parcel-hub/internal/worker"
)

type integrationEnv struct {
	cfg   config.Config
	cache *ratecache.Store
	hubs  *hubstore.AerospikeRepo
	srv   *httptest.Server
}

func setupEnv(t *testing.T, quoteTTL time.Duration) *integrationEnv {
	t.Helper()
	cfg := config.FromEnv()

	cache := ratecache.NewStore(cfg.RedisAddr, cfg.RedisDB, cfg.RedisPoolIdleTime)
	if err := cache.Ping(context.Background()); err != nil {
		_ = cache.Close()
		t.Fatalf("redis ping (%s): %v", cfg.RedisAddr, err)
	}

	// Integration scenarios share Redis DB 0 and reset keys between runs.
	if err := cache.Client().FlushDB(context.Background()).Err(); err != nil {
		_ = cache.Close()
		t.Fatalf("redis flushdb: %v", err)
	}

	hubs, err := hubstore.NewAerospikeRepo(cfg.AerospikeHost, cfg.AerospikePort, cfg.AerospikeNS)
	if err != nil {
		_ = cache.Close()
		t.Fatalf("aerospike connect (%s:%d): %v", cfg.AerospikeHost, cfg.AerospikePort, err)
	}

	srv := httptest.NewServer(api.NewServer(cache, hubs, quoteTTL))
	t.Cleanup(func() {
		srv.Close()
		hubs.Close()
		_ = cache.Close()
	})

	return &integrationEnv{
		cfg:   cfg,
		cache: cache,
		hubs:  hubs,
		srv:   srv,
	}
}

func TestSeededHubAndTariffCatalog(t *testing.T) {
	env := setupEnv(t, 10*time.Second)

	expectedHubs := []struct {
		prefix  string
		hubCode string
	}{
		{"941", "HUB-SFO"},
		{"900", "HUB-LAX"},
		{"981", "HUB-SEA"},
		{"802", "HUB-DEN"},
		{"606", "HUB-ORD"},
		{"752", "HUB-DFW"},
		{"303", "HUB-ATL"},
		{"100", "HUB-JFK"},
		{"021", "HUB-BOS"},
		{"191", "HUB-PHL"},
		{"331", "HUB-MIA"},
		{"850", "HUB-PHX"},
	}

	for _, item := range expectedHubs {
		hub, err := env.hubs.LookupHub(item.prefix)
		if err != nil {
			t.Fatalf("seeded hub lookup %s (%s): %v", item.prefix, item.hubCode, err)
		}
		if hub.Code != item.hubCode {
			t.Fatalf("prefix %s hub = %s, want %s", item.prefix, hub.Code, item.hubCode)
		}
		for zone := 1; zone <= 4; zone++ {
			laneID := fmt.Sprintf("%s-Z%d", item.hubCode, zone)
			tariff, err := env.hubs.LookupTariff(laneID)
			if err != nil {
				t.Fatalf("seeded tariff lookup %s: %v", laneID, err)
			}
			if tariff.BaseCents <= 0 || tariff.PerKgCents <= 0 {
				t.Fatalf("invalid seeded tariff %s: %+v", laneID, tariff)
			}
		}
	}
}

func TestEndToEndQuoteCacheLifecycleAcrossRegions(t *testing.T) {
	env := setupEnv(t, 8*time.Second)

	routes := []struct {
		origin string
		dest   string
		tier   string
		kg     float64
	}{
		{"94107", "10001", "EXPRESS", 6.2},
		{"90012", "60601", "GROUND", 11.4},
		{"98101", "30303", "OVERNIGHT", 3.8},
		{"80202", "02108", "EXPRESS", 9.0},
		{"75201", "33101", "GROUND", 15.5},
		{"85004", "19103", "EXPRESS", 7.1},
	}

	for idx, rt := range routes {
		t.Run(fmt.Sprintf("route_%d_%s_to_%s", idx+1, rt.origin[:3], rt.dest[:3]), func(t *testing.T) {
			if err := env.cache.Client().FlushDB(context.Background()).Err(); err != nil {
				t.Fatalf("flushdb: %v", err)
			}

			body, _ := json.Marshal(pricing.Parcel{
				OriginPostal: rt.origin,
				DestPostal:   rt.dest,
				WeightKg:     rt.kg,
				LengthCm:     36,
				WidthCm:      28,
				HeightCm:     22,
				ServiceTier:  rt.tier,
				Residential:  idx%2 == 0,
			})

			req1, _ := http.NewRequest(http.MethodPost, env.srv.URL+"/v1/quotes", bytes.NewReader(body))
			req1.Header.Set("X-Caller-ID", fmt.Sprintf("int-route-%d", idx))
			r1, err := http.DefaultClient.Do(req1)
			if err != nil {
				t.Fatalf("cold quote request: %v", err)
			}
			if r1.StatusCode != http.StatusOK {
				r1.Body.Close()
				t.Fatalf("cold quote status = %d, want 200", r1.StatusCode)
			}
			var cold pricing.Quote
			_ = json.NewDecoder(r1.Body).Decode(&cold)
			r1.Body.Close()
			if cold.Cached || cold.TotalCents <= 0 {
				t.Fatalf("unexpected cold quote response: %+v", cold)
			}

			time.Sleep(3 * time.Second)
			req2, _ := http.NewRequest(http.MethodPost, env.srv.URL+"/v1/quotes", bytes.NewReader(body))
			req2.Header.Set("X-Caller-ID", fmt.Sprintf("int-route-%d", idx))
			r2, err := http.DefaultClient.Do(req2)
			if err != nil {
				t.Fatalf("warm quote request: %v", err)
			}
			var warm pricing.Quote
			_ = json.NewDecoder(r2.Body).Decode(&warm)
			r2.Body.Close()
			if !warm.Cached || warm.TotalCents != cold.TotalCents {
				t.Fatalf("expected warm cached quote matching %d, got %+v", cold.TotalCents, warm)
			}

			// Let 8s quote TTL expire and confirm fresh recomputation from Aerospike.
			time.Sleep(9 * time.Second)
			req3, _ := http.NewRequest(http.MethodPost, env.srv.URL+"/v1/quotes", bytes.NewReader(body))
			req3.Header.Set("X-Caller-ID", fmt.Sprintf("int-route-%d", idx))
			r3, err := http.DefaultClient.Do(req3)
			if err != nil {
				t.Fatalf("post-expiry quote request: %v", err)
			}
			var refreshed pricing.Quote
			_ = json.NewDecoder(r3.Body).Decode(&refreshed)
			r3.Body.Close()
			if refreshed.Cached {
				t.Fatalf("expected uncached quote after TTL rollover")
			}
		})
	}
}

func TestCarrierCircuitBreakerTripAndCooldownRecovery(t *testing.T) {
	env := setupEnv(t, 5*time.Second)

	carriers := []struct {
		code         string
		originPostal string
	}{
		{"WESTEX", "94107"},
		{"MIDCARGO", "60601"},
		{"EASTAIR", "10001"},
	}

	for _, c := range carriers {
		t.Run("breaker_"+c.code, func(t *testing.T) {
			_ = env.cache.Client().FlushDB(context.Background())

			for n := 1; n <= 3; n++ {
				_, err := env.hubs.RecordCarrierFailure(c.code, 3)
				if n == 3 && !errors.Is(err, hubstore.ErrCarrierTripped) {
					t.Fatalf("expected carrier trip on 3rd failure, got %v", err)
				}
			}

			body, _ := json.Marshal(pricing.Parcel{
				OriginPostal: c.originPostal,
				DestPostal:   "75201",
				WeightKg:     5.0,
				LengthCm:     25,
				WidthCm:      20,
				HeightCm:     15,
				ServiceTier:  "GROUND",
			})

			// While Aerospike 8s failure record lives, quotes on that carrier return 503.
			time.Sleep(2 * time.Second)
			r1, err := http.Post(env.srv.URL+"/v1/quotes", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("tripped quote request: %v", err)
			}
			r1.Body.Close()
			if r1.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("tripped status = %d, want 503", r1.StatusCode)
			}

			// Wait past 8s Aerospike TTL cooldown and verify automatic recovery.
			time.Sleep(8 * time.Second)
			r2, err := http.Post(env.srv.URL+"/v1/quotes", "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("recovered quote request: %v", err)
			}
			r2.Body.Close()
			if r2.StatusCode != http.StatusOK {
				t.Fatalf("recovered status = %d, want 200", r2.StatusCode)
			}
		})
	}
}

func TestShipmentIdempotencyAndManifestSettlement(t *testing.T) {
	env := setupEnv(t, 10*time.Second)
	ctx := context.Background()

	rec := worker.NewReconciler(env.cache.Client(), "int:manifest:queue", 4*time.Second, 2)

	origins := []string{"94107", "98101", "30303", "85004"}
	for idx, origin := range origins {
		idemKey := fmt.Sprintf("int-ship-%d", idx)
		reqBody, _ := json.Marshal(map[string]any{
			"idempotency_key": idemKey,
			"parcel": pricing.Parcel{
				OriginPostal: origin,
				DestPostal:   "10001",
				WeightKg:     4.5 + float64(idx),
				LengthCm:     30,
				WidthCm:      22,
				HeightCm:     18,
				ServiceTier:  "EXPRESS",
			},
		})

		res1, err := http.Post(env.srv.URL+"/v1/shipments", "application/json", bytes.NewReader(reqBody))
		if err != nil {
			t.Fatalf("book shipment %d: %v", idx, err)
		}
		res1.Body.Close()
		if res1.StatusCode != http.StatusCreated {
			t.Fatalf("book shipment %d status = %d, want 201", idx, res1.StatusCode)
		}

		resDup, err := http.Post(env.srv.URL+"/v1/shipments", "application/json", bytes.NewReader(reqBody))
		if err != nil {
			t.Fatalf("dup shipment %d: %v", idx, err)
		}
		resDup.Body.Close()
		if resDup.StatusCode != http.StatusConflict {
			t.Fatalf("dup shipment %d status = %d, want 409", idx, resDup.StatusCode)
		}

		if err := rec.Enqueue(ctx, worker.ManifestEvent{
			ShipmentID:  "shp-" + idemKey,
			CarrierCode: "WESTEX",
			TotalCents:  2400 + int64(idx*150),
		}); err != nil {
			t.Fatalf("enqueue manifest %d: %v", idx, err)
		}

		time.Sleep(5 * time.Second)
	}

	settled, err := rec.RunCycles(ctx, 6, func(ev worker.ManifestEvent) error {
		return nil
	})
	if err != nil {
		t.Fatalf("reconciler cycles: %v", err)
	}
	if settled != len(origins) {
		t.Fatalf("settled manifests = %d, want %d", settled, len(origins))
	}
}
