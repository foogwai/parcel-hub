package pricing

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

var (
	ErrInvalidDimensions = errors.New("parcel dimensions must be positive")
	ErrWeightLimit       = errors.New("parcel exceeds 70kg maximum parcel weight")
	ErrUnknownService    = errors.New("unsupported service tier")
)

type Parcel struct {
	OriginPostal string  `json:"origin_postal"`
	DestPostal   string  `json:"dest_postal"`
	WeightKg     float64 `json:"weight_kg"`
	LengthCm     float64 `json:"length_cm"`
	WidthCm      float64 `json:"width_cm"`
	HeightCm     float64 `json:"height_cm"`
	ServiceTier  string  `json:"service_tier"`
	Residential  bool    `json:"residential"`
}

type Tariff struct {
	LaneID           string
	CarrierCode      string
	Zone             int
	BaseCents        int64
	PerKgCents       int64
	FuelBasisPoints  int64
	ResidentialCents int64
}

type Quote struct {
	LaneID        string  `json:"lane_id"`
	CarrierCode   string  `json:"carrier_code"`
	ServiceTier   string  `json:"service_tier"`
	Zone          int     `json:"zone"`
	BillableKg    float64 `json:"billable_kg"`
	SubtotalCents int64   `json:"subtotal_cents"`
	FuelCents     int64   `json:"fuel_cents"`
	TotalCents    int64   `json:"total_cents"`
	Cached        bool    `json:"cached"`
}

func NormalizePrefix(postal string) string {
	clean := strings.ToUpper(strings.TrimSpace(postal))
	clean = strings.ReplaceAll(clean, " ", "")
	clean = strings.ReplaceAll(clean, "-", "")
	if len(clean) > 3 {
		return clean[:3]
	}
	return clean
}

func ValidateParcel(p Parcel) error {
	if p.WeightKg <= 0 || p.LengthCm <= 0 || p.WidthCm <= 0 || p.HeightCm <= 0 {
		return ErrInvalidDimensions
	}
	if p.WeightKg > 70.0 {
		return ErrWeightLimit
	}
	switch strings.ToUpper(strings.TrimSpace(p.ServiceTier)) {
	case "GROUND", "EXPRESS", "OVERNIGHT":
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrUnknownService, p.ServiceTier)
	}
}

func BillableWeightKg(p Parcel) float64 {
	dimKg := (p.LengthCm * p.WidthCm * p.HeightCm) / 5000.0
	billable := math.Max(p.WeightKg, dimKg)
	return math.Ceil(billable*2.0) / 2.0
}

func TierMultiplier(tier string) float64 {
	switch strings.ToUpper(strings.TrimSpace(tier)) {
	case "EXPRESS":
		return 1.45
	case "OVERNIGHT":
		return 2.15
	default:
		return 1.0
	}
}

func ComputeQuote(p Parcel, t Tariff) (Quote, error) {
	if err := ValidateParcel(p); err != nil {
		return Quote{}, err
	}
	billKg := BillableWeightKg(p)
	mult := TierMultiplier(p.ServiceTier)
	weightCharge := int64(math.Round(billKg * float64(t.PerKgCents) * mult))
	baseCharge := int64(math.Round(float64(t.BaseCents) * mult))
	subtotal := baseCharge + weightCharge
	if p.Residential {
		subtotal += t.ResidentialCents
	}
	fuel := (subtotal*t.FuelBasisPoints + 5000) / 10000
	return Quote{
		LaneID:        t.LaneID,
		CarrierCode:   t.CarrierCode,
		ServiceTier:   strings.ToUpper(strings.TrimSpace(p.ServiceTier)),
		Zone:          t.Zone,
		BillableKg:    billKg,
		SubtotalCents: subtotal,
		FuelCents:     fuel,
		TotalCents:    subtotal + fuel,
	}, nil
}
