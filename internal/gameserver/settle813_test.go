package gameserver

import (
	"context"
	"math"
	"testing"

	"rf4server/internal/proto"
)

// TestSettle813UsesIntegerMassFields 验证 813 前 8 个重量字段按 U32 编码。
// 客户端按整数克重读取，发送 F32 位型会显示错误的重量。
func TestSettle813ReportsActualSkillGain(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	ctx := context.Background()
	f := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: "c.roach", Grade: 1, WeightG: 186, LengthM: 0.1981}
	r := &settleXpResult{totalXP: 35, skillID: 3, skillGain: 0.1}
	obj := srv.buildSettle813(ctx, 1000001, f, r)
	got := float64(proto.F32FromBits(u32Of(obj.Field(8).Val.Field(3).Num)))
	if math.Abs(got-0.1) > 1e-6 {
		t.Fatalf("310.f3=%v, want 0.1", got)
	}
	if got := u32Of(obj.Field(8).Val.Field(2).Num); got != 3 {
		t.Fatalf("有增量时 310.f2=%d, want 3", got)
	}

	// 满级钳到 0 后无熟练度可报：310.f2 必须随 f3 一起归零（官服「无技能
	// 大类」语义），否则客户端渲染出「+0 = 100%」技能加成行。
	r.skillGain = 0
	obj = srv.buildSettle813(ctx, 1000001, f, r)
	got = float64(proto.F32FromBits(u32Of(obj.Field(8).Val.Field(3).Num)))
	if got != 0 {
		t.Fatalf("未增长时 310.f3=%v, want 0", got)
	}
	if got := u32Of(obj.Field(8).Val.Field(2).Num); got != 0 {
		t.Fatalf("未增长时 310.f2=%d, want 0（隐藏技能加成行）", got)
	}
}

func TestSettle813SuppressesReplayedSkillGain(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	ctx := context.Background()
	f := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: "c.roach", Grade: 1, WeightG: 186, LengthM: 0.1981}
	r := &settleXpResult{totalXP: 35, skillID: 2, skillGain: 0.2, replayed: true}
	replayObj := srv.buildSettle813(ctx, 1000001, f, r)
	if got := float64(proto.F32FromBits(u32Of(replayObj.Field(8).Val.Field(3).Num))); got != 0 {
		t.Fatalf("重放 310.f3=%v, want 0", got)
	}
	if got := u32Of(replayObj.Field(8).Val.Field(2).Num); got != 0 {
		t.Fatalf("重放 310.f2=%d, want 0（重放不得再触发熟练度行）", got)
	}
	r.replayed = false
	firstObj := srv.buildSettle813(ctx, 1000001, f, r)
	if got := float64(proto.F32FromBits(u32Of(firstObj.Field(8).Val.Field(3).Num))); math.Abs(got-0.2) > 1e-6 {
		t.Fatalf("首次结算 310.f3=%v, want 0.2", got)
	}
	if got := u32Of(firstObj.Field(8).Val.Field(2).Num); got != 2 {
		t.Fatalf("首次结算 310.f2=%d, want 2", got)
	}
}

func TestSettle813UsesIntegerMassFields(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	ctx := context.Background()
	f := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: "c.roach", Grade: 1, WeightG: 186, LengthM: 0.1981}
	r := &settleXpResult{totalXP: 35, skillID: 1}

	obj := srv.buildSettle813(ctx, 1000001, f, r)
	for idx, want := range []uint32{220, 1200, 2000, 2498} {
		field := obj.Field(idx)
		if got := field.U32(); got != want {
			t.Fatalf("813.f%d=%d，期望 U32 %d（不能是 f32 位型）", idx, got, want)
		}
	}
}

func TestSilverRateForAndSettle813SilverField(t *testing.T) {
	for _, tc := range []struct {
		species string
		grade   int64
		want    float64
	}{
		{"crucian", 2, 0.0563},
		{"c.roach", 2, 0.0990},
		{"crucian", 1, 0.0},
		{"unknown_species", 2, 0.1},
		{"unknown_species", 4, 0.1},
		{"unknown_species", 1, 0.0},
	} {
		if got := silverRateFor(tc.species, tc.grade); got != tc.want {
			t.Fatalf("silverRateFor(%s,%d)=%v, want %v", tc.species, tc.grade, got, tc.want)
		}
	}
	if _, silver := catchValue("crucian", 2, 250); silver != 1 {
		t.Fatalf("catchValue 银价=%d, want 1（round(0.0563*250/28)）", silver)
	}

	srv, _ := newDetachTestServer(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		species string
		grade   int64
		weightG int64
		want    uint64
	}{
		{"table_rate", "crucian", 2, 250, 14},                  // round(0.0563*250)=14
		{"default_rate_grade2", "unknown_species", 2, 250, 25}, // round(0.1*250)=25
		{"no_rate_grade1", "unknown_species", 1, 250, 0},
	} {
		f := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: tc.species, Grade: tc.grade, WeightG: tc.weightG}
		obj := srv.buildSettle813(ctx, 1000001, f, &settleXpResult{})
		if got := u64Of(obj.Field(7).Num); got != tc.want {
			t.Fatalf("%s 813.f7=%d, want %d", tc.name, got, tc.want)
		}
	}
}
