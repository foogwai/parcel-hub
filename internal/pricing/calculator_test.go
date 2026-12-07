package pricing

import (
	"errors"
	"testing"
)

func TestBillableWeightAndQuotes(t *testing.T) {
	tariff := Tariff{
		LaneID:           "HUB-SFO-Z2",
		CarrierCode:      "WESTEX",
		Zone:             2,
		BaseCents:        780,
		PerKgCents:       195,
		FuelBasisPoints:  850,
		ResidentialCents: 320,
	}

	cases := []struct {
		name       string
		parcel     Parcel
		wantBillKg float64
		wantErr    error
	}{
		{
			name: "dimensional weight dominates light box",
			parcel: Parcel{
				OriginPostal: "94107",
				DestPostal:   "98101",
				WeightKg:     2.2,
				LengthCm:     50,
				WidthCm:      40,
				HeightCm:     30,
				ServiceTier:  "ground",
				Residential:  true,
			},
			wantBillKg: 12.0,
		},
		{
			name: "actual weight rounds to half kilogram",
			parcel: Parcel{
				OriginPostal: "941-05",
				DestPostal:   "80202",
				WeightKg:     14.2,
				LengthCm:     30,
				WidthCm:      25,
				HeightCm:     20,
				ServiceTier:  "EXPRESS",
			},
			wantBillKg: 14.5,
		},
		{
			name: "rejects overweight parcel",
			parcel: Parcel{
				OriginPostal: "94107",
				DestPostal:   "10001",
				WeightKg:     71.0,
				LengthCm:     40,
				WidthCm:      40,
				HeightCm:     40,
				ServiceTier:  "GROUND",
			},
			wantErr: ErrWeightLimit,
		},
		{
			name: "rejects unknown tier",
			parcel: Parcel{
				OriginPostal: "94107",
				DestPostal:   "10001",
				WeightKg:     4.0,
				LengthCm:     20,
				WidthCm:      20,
				HeightCm:     20,
				ServiceTier:  "DRONE",
			},
			wantErr: ErrUnknownService,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := ComputeQuote(tc.parcel, tariff)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got err %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if q.BillableKg != tc.wantBillKg {
				t.Fatalf("billable kg = %.1f, want %.1f", q.BillableKg, tc.wantBillKg)
			}
			if q.TotalCents != q.SubtotalCents+q.FuelCents {
				t.Fatalf("total %d != subtotal %d + fuel %d", q.TotalCents, q.SubtotalCents, q.FuelCents)
			}
		})
	}
}
