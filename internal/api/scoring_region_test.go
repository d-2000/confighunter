package api

import "testing"

func TestValidScoringRegion(t *testing.T) {
	tests := []struct {
		region string
		valid  bool
	}{
		{region: "external", valid: true},
		{region: "iran-vps", valid: true},
		{region: "eu_west_1", valid: true},
		{region: "1region", valid: true},
		{region: "", valid: false},
		{region: "-iran", valid: false},
		{region: "_iran", valid: false},
		{region: "Iran-VPS", valid: false},
		{region: "iran/vps", valid: false},
		{region: "iran vps", valid: false},
		{region: "abcdefghijklmnopqrstuvwxyz1234567", valid: false},
	}
	for _, test := range tests {
		t.Run(test.region, func(t *testing.T) {
			if got := validScoringRegion(test.region); got != test.valid {
				t.Fatalf("validScoringRegion(%q) = %v, want %v", test.region, got, test.valid)
			}
		})
	}
}
