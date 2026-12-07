package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/foogwai/parcel-hub/internal/hubstore"
	"github.com/foogwai/parcel-hub/internal/pricing"
	"github.com/foogwai/parcel-hub/internal/ratecache"
)

type stubHubReader struct {
	hubs     map[string]hubstore.Hub
	tariffs  map[string]pricing.Tariff
	failures map[string]int64
}

func newStubHubReader() *stubHubReader {
	return &stubHubReader{
		hubs: map[string]hubstore.Hub{
			"941": {Code: "HUB-SFO", Region: "US-WEST", CarrierCode: "WESTEX", DefaultZone: 2, ActiveRoutes: 4},
			"606": {Code: "HUB-ORD", Region: "US-MID", CarrierCode: "MIDCARGO", DefaultZone: 3, ActiveRoutes: 4},
		},
		tariffs: map[string]pricing.Tariff{
			"HUB-SFO-Z1": {LaneID: "HUB-SFO-Z1", CarrierCode: "WESTEX", Zone: 1, BaseCents: 690, PerKgCents: 160, FuelBasisPoints: 800, ResidentialCents: 290},
			"HUB-SFO-Z2": {LaneID: "HUB-SFO-Z2", CarrierCode: "WESTEX", Zone: 2, BaseCents: 780, PerKgCents: 185, FuelBasisPoints: 850, ResidentialCents: 310},
			"HUB-SFO-Z3": {LaneID: "HUB-SFO-Z3", CarrierCode: "WESTEX", Zone: 3, BaseCents: 890, PerKgCents: 210, FuelBasisPoints: 900, ResidentialCents: 340},
			"HUB-SFO-Z4": {LaneID: "HUB-SFO-Z4", CarrierCode: "WESTEX", Zone: 4, BaseCents: 1020, PerKgCents: 245, FuelBasisPoints: 950, ResidentialCents: 375},
			"HUB-ORD-Z1": {LaneID: "HUB-ORD-Z1", CarrierCode: "MIDCARGO", Zone: 1, BaseCents: 710, PerKgCents: 170, FuelBasisPoints: 820, ResidentialCents: 300},
			"HUB-ORD-Z2": {LaneID: "HUB-ORD-Z2", CarrierCode: "MIDCARGO", Zone: 2, BaseCents: 810, PerKgCents: 195, FuelBasisPoints: 870, ResidentialCents: 325},
			"HUB-ORD-Z3": {LaneID: "HUB-ORD-Z3", CarrierCode: "MIDCARGO", Zone: 3, BaseCents: 930, PerKgCents: 220, FuelBasisPoints: 910, ResidentialCents: 350},
			"HUB-ORD-Z4": {LaneID: "HUB-ORD-Z4", CarrierCode: "MIDCARGO", Zone: 4, BaseCents: 1080, PerKgCents: 255, FuelBasisPoints: 960, ResidentialCents: 380},
		},
		failures: map[string]int64{},
	}
}

func (s *stubHubReader) LookupHub(prefix string) (hubstore.Hub, error) {
	h, ok := s.hubs[prefix]
	if !ok {
		return hubstore.Hub{}, hubstore.ErrHubNotFound
	}
	return h, nil
}

func (s *stubHubReader) LookupTariff(laneID string) (pricing.Tariff, error) {
	t, ok := s.tariffs[laneID]
	if !ok {
		return pricing.Tariff{}, hubstore.ErrTariffNotFound
	}
	return t, nil
}

func (s *stubHubReader) RecordCarrierFailure(carrier string, threshold int64) (int64, error) {
	s.failures[carrier]++
	if s.failures[carrier] >= threshold {
		return s.failures[carrier], hubstore.ErrCarrierTripped
	}
	return s.failures[carrier], nil
}

func (s *stubHubReader) CarrierHealthy(carrier string, threshold int64) (bool, error) {
	return s.failures[carrier] < threshold, nil
}

func TestQuoteAndShipmentHandlersWithRedisWindows(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	cache := ratecache.NewStore(addr, 0, 30*time.Second)
	defer cache.Close()

	stub := newStubHubReader()
	srv := httptest.NewServer(NewServer(cache, stub, 10*time.Second))
	defer srv.Close()

	// Health endpoint check.
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", resp.StatusCode)
	}

	// Quote cache hit + TTL refresh across two cycles.
	payload := pricing.Parcel{
		OriginPostal: "94107",
		DestPostal:   "60601",
		WeightKg:     8.4,
		LengthCm:     32,
		WidthCm:      24,
		HeightCm:     18,
		ServiceTier:  "EXPRESS",
		Residential:  true,
	}
	body, _ := json.Marshal(payload)

	for cycle := 0; cycle < 2; cycle++ {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/quotes", bytes.NewReader(body))
		req.Header.Set("X-Caller-ID", fmt.Sprintf("api-unit-%d", cycle))
		r1, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("quote miss call: %v", err)
		}
		var q1 pricing.Quote
		_ = json.NewDecoder(r1.Body).Decode(&q1)
		r1.Body.Close()
		if q1.Cached {
			t.Fatalf("cycle %d: expected uncached quote on cold read", cycle)
		}

		time.Sleep(3 * time.Second)
		req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/quotes", bytes.NewReader(body))
		req2.Header.Set("X-Caller-ID", fmt.Sprintf("api-unit-%d", cycle))
		r2, err := http.DefaultClient.Do(req2)
		if err != nil {
			t.Fatalf("quote cached call: %v", err)
		}
		var q2 pricing.Quote
		_ = json.NewDecoder(r2.Body).Decode(&q2)
		r2.Body.Close()
		if !q2.Cached || q2.TotalCents != q1.TotalCents {
			t.Fatalf("cycle %d: expected cache hit matching total", cycle)
		}
		time.Sleep(9 * time.Second)
	}

	// Shipment idempotency window (4s TTL in handler).
	idem := fmt.Sprintf("unit-book-%d", time.Now().UnixNano())
	sBody, _ := json.Marshal(map[string]any{
		"idempotency_key": idem,
		"parcel":          payload,
	})
	s1, err := http.Post(srv.URL+"/v1/shipments", "application/json", bytes.NewReader(sBody))
	if err != nil {
		t.Fatalf("shipment 1: %v", err)
	}
	s1.Body.Close()
	if s1.StatusCode != http.StatusCreated {
		t.Fatalf("shipment 1 status = %d, want 201", s1.StatusCode)
	}

	s2, err := http.Post(srv.URL+"/v1/shipments", "application/json", bytes.NewReader(sBody))
	if err != nil {
		t.Fatalf("shipment dup: %v", err)
	}
	s2.Body.Close()
	if s2.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409", s2.StatusCode)
	}

	time.Sleep(5 * time.Second)
	s3, err := http.Post(srv.URL+"/v1/shipments", "application/json", bytes.NewReader(sBody))
	if err != nil {
		t.Fatalf("shipment after window: %v", err)
	}
	s3.Body.Close()
	if s3.StatusCode != http.StatusCreated {
		t.Fatalf("post-window status = %d, want 201", s3.StatusCode)
	}
}
