package paint

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestNormalizeFixedAndSharedPoints(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want FixedPoint
	}{
		{"origin", `{"x":0,"z":0,"gx":5,"gz":-3,"radius":-1,"shape":"ROUND","source":"  "}`,
			FixedPoint{XPresent: true, ZPresent: true}},
		{"missing x", `{"gx":-2,"gz":5,"z":0,"radius":4.25,"shape":"round","source":" manual "}`,
			FixedPoint{X: -12, GX: -2, ZPresent: true, Radius: 4.3, Shape: "round", Source: "manual"}},
		{"null z", `{"gx":7,"gz":2,"x":0,"z":null,"shape":" round ","source":"group_shared"}`,
			FixedPoint{XPresent: true, Z: 20, GZ: 2, Source: "group_shared"}},
		{"legacy grid", `{"gx":0,"gz":-1,"shape":"unknown","source":"legacy"}`,
			FixedPoint{X: 4, Z: -4, GZ: -1, Source: "legacy"}},
		{"round before floor", `{"x":7.96,"z":-8.04,"gx":2,"gz":3,"shape":"lure","radius":1499.96}`,
			FixedPoint{X: 8, Z: -8, GX: 1, GZ: -1, XPresent: true, ZPresent: true, Shape: "lure", Radius: 1500}},
		{"either side of grid", `{"x":-8.06,"z":7.94,"radius":2695}`,
			FixedPoint{X: -8.1, Z: 7.9, GX: -2, XPresent: true, ZPresent: true, Radius: 2695}},
		{"world limits", `{"x":65536,"z":-65536}`,
			FixedPoint{X: 65536, Z: -65536, GX: 8192, GZ: -8192, XPresent: true, ZPresent: true}},
		{"outside world", `{"x":-70000,"z":70000}`,
			FixedPoint{X: -65536, Z: 65536, GX: -8192, GZ: 8192, XPresent: true, ZPresent: true}},
		{"one axis outside", `{"x":70000,"z":24000}`,
			FixedPoint{X: 65536, Z: 24000, GX: 8192, GZ: 3000, XPresent: true, ZPresent: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fp FixedPoint
			if err := json.Unmarshal([]byte(tc.raw), &fp); err != nil {
				t.Fatal(err)
			}
			p := FishPaint{FixedPoints: []FixedPoint{fp}, SharedPoints: []FixedPoint{fp}}
			shared := tc.want
			shared.Source = "group_shared"
			// SaveFishPaint 在旧列回填前后都会归一。
			for pass := 1; pass <= 2; pass++ {
				p.NormalizeFixedPoints()
				p.NormalizeSharedPoints()
				if len(p.FixedPoints) != 1 || p.FixedPoints[0] != tc.want {
					t.Fatalf("pass %d fixed = %+v, want %+v", pass, p.FixedPoints, tc.want)
				}
				if len(p.SharedPoints) != 1 || p.SharedPoints[0] != shared {
					t.Fatalf("pass %d shared = %+v, want %+v", pass, p.SharedPoints, shared)
				}
			}
		})
	}
}

func TestNormalizePointSlices(t *testing.T) {
	for _, empty := range [][]FixedPoint{nil, {}} {
		p := FishPaint{FixedPoints: empty, SharedPoints: empty}
		p.NormalizeFixedPoints()
		p.NormalizeSharedPoints()
		if len(p.FixedPoints) != 0 || (p.FixedPoints == nil) != (empty == nil) || p.SharedPoints != nil {
			t.Fatalf("input %#v: fixed=%#v shared=%#v", empty, p.FixedPoints, p.SharedPoints)
		}
	}

	a := FixedPoint{X: -0.14, Z: -9, Active: true, PX: 2.34, PZ: 5.67, Hidden: true, Dormant: true}
	b := FixedPoint{X: 1, Z: 2, Source: " manual "}
	input := []FixedPoint{a, b, a}
	p := FishPaint{FixedPoints: input, SharedPoints: input}
	p.NormalizeFixedPoints()
	p.NormalizeSharedPoints()
	if !slices.Equal(input, []FixedPoint{a, b, a}) {
		t.Fatalf("input changed: %+v", input)
	}
	a.X, a.GX, a.GZ = -0.1, -1, -2
	b.Source = "manual"
	if !slices.Equal(p.FixedPoints, []FixedPoint{a, b, a}) {
		t.Fatalf("fixed = %+v", p.FixedPoints)
	}
	a.Source, b.Source = "group_shared", "group_shared"
	if !slices.Equal(p.SharedPoints, []FixedPoint{a, b, a}) {
		t.Fatalf("shared = %+v", p.SharedPoints)
	}
}

func TestNormalizeFixedPointsKeepsRawCatchPosition(t *testing.T) {
	fp := FixedPoint{X: 39.96, Z: 0, XPresent: true, ZPresent: true, Source: " catch_table "}
	p := FishPaint{FixedPoints: []FixedPoint{fp}, SharedPoints: []FixedPoint{fp}}
	p.NormalizeFixedPoints()
	p.NormalizeFixedPoints()
	p.NormalizeSharedPoints()
	if x, z, ok := p.FixedPoints[0].CatchPosition(); !ok || x != 39.96 || z != 0 || p.FixedPoints[0].X != 40 {
		t.Fatalf("fixed = %+v, catch = (%v,%v,%t)", p.FixedPoints, x, z, ok)
	}
	if got := p.SharedPoints[0]; got.Source != "group_shared" || got.catchXZ != nil || got.X != 40 {
		t.Fatalf("shared = %+v", got)
	}
}
