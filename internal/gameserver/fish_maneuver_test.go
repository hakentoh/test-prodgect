package gameserver

import (
	"math"
	"testing"
)

func TestSpeciesFightManeuvers(t *testing.T) {
	s, _ := newRigTestServer(t)
	for _, sp := range []string{"n.pike", "chartus_kuoriius", "a_char", "e.chub", "riv_rb_trout"} {
		t.Run(sp, func(t *testing.T) {
			f := &RolledFish{FishGUID: newFishGUID(), Species: sp, WeightG: 8500, Grade: 2}
			fish := s.buildFish27(f, "", "", 5)
			curves := fish.Field(21).Val
			_, base := s.fightCurvePoolFor(sp)
			if curves == nil || len(curves.Items) != len(base) || len(base) == 0 {
				t.Fatal("缺少完整搏鱼动作组")
			}
			pull := protoF32Field(fish, 8)
			var surface, roll, hold, shortDive bool
			for i, row := range curves.Items {
				for _, col := range []int{8, 9} {
					want := base[i][col] * pull / base[0][8]
					if math.Abs(protoF32Field(row, col)-want) > 0.0001 {
						t.Fatalf("动作 %d 改变了张力比例", i)
					}
				}
				weight, minSec, maxSec := protoF32Field(row, 1), protoF32Field(row, 2), protoF32Field(row, 3)
				stage := row.Field(0)
				switch stage.U32() {
				case 306:
					surface = weight >= 0.3 && minSec >= 10 && maxSec >= 20
				case 305:
					roll = weight >= 0.05
				case 302:
					if weight >= 0.2 && minSec >= 2 && maxSec <= 6 && protoF32Field(row, 5) <= 0.5 && protoF32Field(row, 8) >= pull*0.7 {
						hold = true
					}
					if weight >= 0.5 && maxSec < 1 {
						shortDive = true
					}
				}
			}
			switch sp {
			case "n.pike":
				if !surface || !roll || !shortDive {
					t.Fatal("狗鱼应兼有水面洗鳃、翻滚和短潜")
				}
			case "a_char", "chartus_kuoriius":
				if !hold || !shortDive {
					t.Fatal("红点鲑应在短潜之外保留低速持续打桩")
				}
			default:
				if hold || surface {
					t.Fatal("共享曲线池的其他鱼种受到影响")
				}
			}
		})
	}
}
