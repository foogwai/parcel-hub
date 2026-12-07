package hubstore

import (
	"errors"
	"fmt"

	as "github.com/aerospike/aerospike-client-go/v7"
	astypes "github.com/aerospike/aerospike-client-go/v7/types"
	"github.com/foogwai/parcel-hub/internal/pricing"
)

var (
	ErrHubNotFound    = errors.New("origin hub record not found")
	ErrTariffNotFound = errors.New("tariff lane record not found")
	ErrCarrierTripped = errors.New("carrier circuit breaker open")
)

type Hub struct {
	Code         string
	Region       string
	CarrierCode  string
	DefaultZone  int
	ActiveRoutes int
}

type Reader interface {
	LookupHub(prefix string) (Hub, error)
	LookupTariff(laneID string) (pricing.Tariff, error)
	RecordCarrierFailure(carrier string, threshold int64) (int64, error)
	CarrierHealthy(carrier string, threshold int64) (bool, error)
}

type AerospikeRepo struct {
	client    *as.Client
	namespace string
}

func NewAerospikeRepo(host string, port int, namespace string) (*AerospikeRepo, error) {
	policy := as.NewClientPolicy()
	client, err := as.NewClientWithPolicy(policy, host, port)
	if err != nil {
		return nil, err
	}
	return &AerospikeRepo{
		client:    client,
		namespace: namespace,
	}, nil
}

func (r *AerospikeRepo) Client() *as.Client {
	return r.client
}

func (r *AerospikeRepo) Close() {
	if r.client != nil {
		r.client.Close()
	}
}

func (r *AerospikeRepo) LookupHub(prefix string) (Hub, error) {
	key, err := as.NewKey(r.namespace, "hubs", prefix)
	if err != nil {
		return Hub{}, err
	}
	rec, err := r.client.Get(nil, key)
	if err != nil {
		if err.Matches(astypes.KEY_NOT_FOUND_ERROR) {
			return Hub{}, fmt.Errorf("%w: %s", ErrHubNotFound, prefix)
		}
		return Hub{}, err
	}
	if rec == nil {
		return Hub{}, fmt.Errorf("%w: %s", ErrHubNotFound, prefix)
	}
	return Hub{
		Code:         binString(rec.Bins, "hub_code"),
		Region:       binString(rec.Bins, "region"),
		CarrierCode:  binString(rec.Bins, "carrier"),
		DefaultZone:  int(binInt(rec.Bins, "zone")),
		ActiveRoutes: int(binInt(rec.Bins, "routes")),
	}, nil
}

func (r *AerospikeRepo) LookupTariff(laneID string) (pricing.Tariff, error) {
	key, err := as.NewKey(r.namespace, "tariffs", laneID)
	if err != nil {
		return pricing.Tariff{}, err
	}
	rec, err := r.client.Get(nil, key)
	if err != nil {
		if err.Matches(astypes.KEY_NOT_FOUND_ERROR) {
			return pricing.Tariff{}, fmt.Errorf("%w: %s", ErrTariffNotFound, laneID)
		}
		return pricing.Tariff{}, err
	}
	if rec == nil {
		return pricing.Tariff{}, fmt.Errorf("%w: %s", ErrTariffNotFound, laneID)
	}
	return pricing.Tariff{
		LaneID:           laneID,
		CarrierCode:      binString(rec.Bins, "carrier"),
		Zone:             int(binInt(rec.Bins, "zone")),
		BaseCents:        binInt(rec.Bins, "base_cents"),
		PerKgCents:       binInt(rec.Bins, "per_kg_cents"),
		FuelBasisPoints:  binInt(rec.Bins, "fuel_bps"),
		ResidentialCents: binInt(rec.Bins, "res_cents"),
	}, nil
}

func (r *AerospikeRepo) RecordCarrierFailure(carrier string, threshold int64) (int64, error) {
	key, err := as.NewKey(r.namespace, "carrier_health", carrier)
	if err != nil {
		return 0, err
	}
	wp := as.NewWritePolicy(0, 8)
	rec, err := r.client.Operate(wp, key, as.AddOp(as.NewBin("failures", 1)), as.GetBinOp("failures"))
	if err != nil {
		return 0, err
	}
	count := binInt(rec.Bins, "failures")
	if count >= threshold {
		return count, ErrCarrierTripped
	}
	return count, nil
}

func (r *AerospikeRepo) CarrierHealthy(carrier string, threshold int64) (bool, error) {
	key, err := as.NewKey(r.namespace, "carrier_health", carrier)
	if err != nil {
		return false, err
	}
	rec, err := r.client.Get(nil, key)
	if err != nil && !err.Matches(astypes.KEY_NOT_FOUND_ERROR) {
		return false, err
	}
	if rec == nil {
		return true, nil
	}
	return binInt(rec.Bins, "failures") < threshold, nil
}

func binString(bins as.BinMap, name string) string {
	v, ok := bins[name]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func binInt(bins as.BinMap, name string) int64 {
	v, ok := bins[name]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}
