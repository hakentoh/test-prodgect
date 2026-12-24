package baitfirst

import (
	"math"
	"testing"
)

func TestEvidenceTierToBaitTier(t *testing.T) {
	for ev, want := range map[int]int{0: TierBad, 1: TierBad, 2: TierMid, 3: TierGood, 4: TierGood} {
		if got := EvidenceTierToBaitTier(ev); got != want {
			t.Errorf("tier %d: got %d, want %d", ev, got, want)
		}
	}
}

func TestClassifyTier(t *testing.T) {
	noRoll := func() float64 { t.Fatal("unexpected roll"); return 0 }
	roll := func(v float64) func() float64 { return func() float64 { return v } }
	for _, tc := range []struct {
		name              string
		found             bool
		tier              int
		pct               float64
		known, lure, only bool
		rng               func() float64
		want              int
	}{
		{"good evidence", true, TierGood, 0, true, true, true, noRoll, TierGood},
		{"mid evidence", true, TierMid, 5, true, true, true, noRoll, TierMid},
		{"bad evidence", true, TierBad, 5, true, true, true, noRoll, TierBad},
		{"5%", false, 0, 5, true, true, true, noRoll, TierGood},
		{"4.99%", false, 0, 4.99, true, true, true, noRoll, TierMid},
		{"1%", false, 0, 1, true, true, true, noRoll, TierMid},
		{"0.99%", false, 0, .99, true, true, true, noRoll, TierBad},
		{"0.5%", false, 0, .5, true, true, true, noRoll, TierBad},
		{"0%", false, 0, 0, true, true, true, noRoll, TierBad},
		{"natural", false, 0, -1, false, false, true, noRoll, TierBad},
		{"mixed", false, 0, -1, false, true, false, noRoll, TierBad},
		{"roll 0", false, 0, -1, false, true, true, roll(0), TierGood},
		{"roll .49", false, 0, -1, false, true, true, roll(.49), TierGood},
		{"roll .5", false, 0, -1, false, true, true, roll(.5), TierMid},
		{"roll .99", false, 0, -1, false, true, true, roll(.99), TierMid},
		{"preview", false, 0, -1, false, true, true, nil, TierMid},
	} {
		if got := ClassifyTier(tc.found, tc.tier, tc.pct, tc.known, tc.lure, tc.only, tc.rng); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestIsLureOnlyDiet(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"lure":0.6,"plant":0.09}`:           true,
		`{"lure":0.6,"plant":0.1}`:            false,
		`{"lure":0.59}`:                       false,
		`{"lure":1,"plant":0.01,"worm":0.2}`:  false,
		`{"lure":1,"plant":0.09,"worm":0.09}`: true,
		"":                                    false,
		"{":                                   false,
		"null":                                false,
	} {
		if got := IsLureOnlyDiet(raw); got != want {
			t.Errorf("%q: got %t, want %t", raw, got, want)
		}
	}
}

func TestResolveDenomFloor(t *testing.T) {
	for _, tc := range []struct {
		enabled   bool
		raw, want float64
	}{
		{false, 80, 0}, {false, math.NaN(), 0}, {true, math.NaN(), 124}, {true, math.Inf(1), 124}, {true, math.Inf(-1), 124},
		{true, -1, 124}, {true, 0, 124}, {true, .5, 124}, {true, .99, 124}, {true, 1, 1}, {true, 124, 124}, {true, 100000, 100000}, {true, 100000.1, 100000},
	} {
		if got := ResolveDenomFloor(tc.enabled, tc.raw); got != tc.want {
			t.Errorf("enabled=%t raw=%g: got %g, want %g", tc.enabled, tc.raw, got, tc.want)
		}
	}
}
