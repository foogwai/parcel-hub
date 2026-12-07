package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/foogwai/parcel-hub/internal/config"
	"github.com/foogwai/parcel-hub/internal/hubstore"
	"github.com/foogwai/parcel-hub/internal/pricing"
	"github.com/foogwai/parcel-hub/internal/ratecache"
)

type Server struct {
	cache    *ratecache.Store
	hubs     hubstore.Reader
	cacheTTL time.Duration
	mux      *http.ServeMux
}

func NewServer(cache *ratecache.Store, hubs hubstore.Reader, cacheTTL time.Duration) *Server {
	s := &Server{
		cache:    cache,
		hubs:     hubs,
		cacheTTL: cacheTTL,
		mux:      http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("POST /v1/quotes", s.handleQuote)
	s.mux.HandleFunc("POST /v1/shipments", s.handleShipment)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqID := r.Header.Get("X-Request-ID")
	if reqID == "" {
		reqID = fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	w.Header().Set("X-Request-ID", reqID)
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	redisOK := s.cache.Ping(r.Context()) == nil
	status := http.StatusOK
	if !redisOK {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{
		"service":  "parcel-hub",
		"region":   "us-multi",
		"version":  config.ServiceVersion,
		"redis_ok": redisOK,
	})
}

func (s *Server) handleQuote(w http.ResponseWriter, r *http.Request) {
	caller := r.Header.Get("X-Caller-ID")
	if caller == "" {
		caller = "anonymous"
	}
	if err := s.cache.AllowRequest(r.Context(), caller, 25, 2*time.Second); err != nil {
		if errors.Is(err, ratecache.ErrRateLimited) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	var p pricing.Parcel
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	if err := pricing.ValidateParcel(p); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}

	cacheKey := ratecache.QuoteKey(p)
	if q, err := s.cache.GetQuote(r.Context(), cacheKey); err == nil {
		writeJSON(w, http.StatusOK, q)
		return
	}

	prefix := pricing.NormalizePrefix(p.OriginPostal)
	hub, err := s.hubs.LookupHub(prefix)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}

	healthy, err := s.hubs.CarrierHealthy(hub.CarrierCode, 3)
	if err != nil || !healthy {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "carrier route unavailable"})
		return
	}

	destZone := deriveZone(hub.DefaultZone, pricing.NormalizePrefix(p.DestPostal))
	laneID := fmt.Sprintf("%s-Z%d", hub.Code, destZone)
	tariff, err := s.hubs.LookupTariff(laneID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	quote, err := pricing.ComputeQuote(p, tariff)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}

	_ = s.cache.PutQuote(r.Context(), cacheKey, quote, s.cacheTTL)
	writeJSON(w, http.StatusOK, quote)
}

type shipmentReq struct {
	IdempotencyKey string         `json:"idempotency_key"`
	Parcel         pricing.Parcel `json:"parcel"`
}

func (s *Server) handleShipment(w http.ResponseWriter, r *http.Request) {
	var req shipmentReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.IdempotencyKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "idempotency_key and parcel required"})
		return
	}
	claimed, err := s.cache.ClaimIdempotency(r.Context(), req.IdempotencyKey, 4*time.Second)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !claimed {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "duplicate shipment booking within window"})
		return
	}
	prefix := pricing.NormalizePrefix(req.Parcel.OriginPostal)
	hub, err := s.hubs.LookupHub(prefix)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	destZone := deriveZone(hub.DefaultZone, pricing.NormalizePrefix(req.Parcel.DestPostal))
	laneID := fmt.Sprintf("%s-Z%d", hub.Code, destZone)
	tariff, err := s.hubs.LookupTariff(laneID)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	quote, err := pricing.ComputeQuote(req.Parcel, tariff)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"shipment_id": "shp-" + req.IdempotencyKey,
		"hub_code":    hub.Code,
		"quote":       quote,
	})
}

func deriveZone(baseZone int, destPrefix string) int {
	if len(destPrefix) == 0 {
		return baseZone
	}
	offset := int(destPrefix[0]) % 4
	return (baseZone+offset)%4 + 1
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
