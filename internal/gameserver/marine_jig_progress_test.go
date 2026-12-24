package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestNorthSeaJigProgress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rig   int64
		level string
		cat   int64
		multi bool
	}{
		{"simple", 6, evLocNorthSea, 11, false},
		{"lure", 51, evLocNorthSea, 11, true},
		{"fillet", 52, evLocNorthSea, 11, true},
		{"inland", 6, "level_001_lake", 2, false},
		{"spinner", 5, evLocNorthSea, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newProgressSrv(t)
			progressNotificationProfile(t, s, 5, baseXp(5))
			sess, _ := progressNotificationSession(t, s, 1791)
			uid := sess.Userid
			if err := db.AddSkillPoints(t.Context(), uid, 2, 15); err != nil {
				t.Fatal(err)
			}
			setSkillGainCache(s, "skill_gain_pct_11", 100)
			s.randFloat = func() float64 { return 0 }
			fish := func() *RolledFish {
				return &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2, WeightG: 642, LengthM: .28, LocLevel: tc.level}
			}
			st := s.stateFor(uid)
			st.mu.Lock()
			st.Pending, st.Hooked, st.RigType = fish(), true, tc.rig
			want := .2
			if tc.multi {
				st.Extra = []*RolledFish{fish()}
				want = .4
			}
			st.mu.Unlock()
			for i := 0; i < 2; i++ {
				body, ok := s.fishingEndSettle(&Ctx{Sess: sess, Main: 14, Sub: 4, Log: logging.Discard()})
				if !ok || len(body) == 0 {
					t.Fatal("missing settlement")
				}
				v, _, err := proto.DecodeValue(body, 0, sess.Table())
				if err != nil {
					t.Fatal(err)
				}
				cat := v.Field(6).Val.ArgItem(0)
				base := 0.0
				if tc.cat == 2 {
					base = 15
				}
				if cat.Fields[0].U32() != uint32(tc.cat) || math.Abs(float64(proto.F32FromBits(cat.Fields[1].U32()))-base-want) > 1e-5 {
					t.Fatalf("panel cat=%d points=%g want %d/%g", cat.Fields[0].U32(), proto.F32FromBits(cat.Fields[1].U32()), tc.cat, base+want)
				}
				gain := want
				if i == 1 {
					gain = 0
				}
				if got := progressCatchSkillGain(t, v); math.Abs(got-gain) > 1e-5 {
					t.Fatalf("gain=%g want %g", got, gain)
				}
				for id, points := range map[int64]float64{2: 15, 11: 0} {
					if id == tc.cat {
						points += want
					}
					if got, err := db.GetSkillPoints(t.Context(), uid, id); err != nil || math.Abs(got-points) > 1e-6 {
						t.Fatalf("cat %d=%g want %g err=%v", id, got, points, err)
					}
				}
			}
		})
	}
}

func TestMarineRodSkillRefreshOnTakeAndPut(t *testing.T) {
	s, gear := effectiveSkillTestServer(t)
	sess, received := progressNotificationSession(t, s, 1792)
	spin, err := s.CreateItem(t.Context(), sess.Userid, "cast_10163_M100HH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.AddSkillPoints(t.Context(), sess.Userid, 2, 15); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		sub          int
		rod          string
		spin, marine float32
	}{
		{7, spin.GUID, 10, 0}, {7, gear, 0, 5}, {8, gear, 0, 0},
	} {
		sub := step.sub
		c := dynamicTestCtx(s, rigRequestTree(t, proto.Guid(step.rod)))
		c.Main, c.Sub, c.Sess = 17, sub, sess

		if sub == 7 {
			if body, ok := hRodTake(c); !ok || len(body) == 0 {
				t.Fatal("take failed")
			}
			for _, fn := range c.afterResponse {
				fn()
			}

		} else {
			hRodPut(c)
		}
		batch := progressNotificationBatch(t, sess, received)
		if progressNotificationCount(batch, 4) != 1 {
			t.Fatalf("17/%d missing skill refresh", sub)
		}
		for _, env := range batch {
			if env.Main != 2 || env.Sub != 4 {
				continue
			}
			v, _, err := proto.DecodeValue(env.Body, 0, sess.Table())
			if err != nil {
				t.Fatal(err)
			}
			spinCat := skillCategoryForTest(t, v.ArgItem(0), 2)
			if base, bonus := proto.F32FromBits(spinCat.Fields[1].U32()), proto.F32FromBits(spinCat.Fields[2].U32()); base != 15 || bonus != step.spin {
				t.Fatalf("spin=%g+%g want 15+%g", base, bonus, step.spin)
			}
			want := step.marine
			cat := skillCategoryForTest(t, v.ArgItem(0), 11)
			if got := proto.F32FromBits(cat.Fields[2].U32()); got != want {
				t.Fatalf("17/%d bonus=%g want %g", sub, got, want)
			}
		}
	}
}
