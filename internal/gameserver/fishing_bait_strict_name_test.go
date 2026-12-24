package gameserver

import (
	"testing"
	"time"
)

// 沃尔霍夫河的本湖图鉴名是“大西洋鲑”，严格食谱沿用全局的“大西洋鲑鱼”。
// 两份内置清单的拟饵和动作条件不同，不能跟随后台覆盖的本湖选名。
func TestBaitStrictSalmonWikiName(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	setBaitRuleSwitch(t, s, "1")
	setBaitRuleTunable(t, s, "bait_exact_only", "1")
	var count int
	if err := db.SQL.QueryRow(`SELECT count(*) FROM fish_bait_override`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("隔离库覆盖数=%d err=%v", count, err)
	}
	c := fishRollContext{cache: newFishingRollCache(), loc: "level_005_volhov", rigType: 5,
		boatKnown: true, now: time.Unix(1_800_000_000, 0)}
	loc := s.cachedResolveStatLoc(ctx, c, c.loc)
	if loc != "沃尔霍夫河" {
		t.Fatalf("统计水域=%q", loc)
	}
	const moving, still = 0x400, 0x200 // 匀速收线、水中静止
	for _, tc := range []struct {
		id, name     string
		mask         uint32
		onBoat, want bool
	}{
		{"crank_s_1911", "Orig Crank 9-006", moving, true, true},
		{"hm_crank_130f_001_hq", "Balsa Crank 130F-001", moving, true, true},
		{"hm_crank_130f_001_hq", "Balsa Crank 130F-001", moving, false, false},
		{"hm_crank_130f_001_hq", "Balsa Crank 130F-001", still, true, false},
	} {
		bait, ok := s.cachedBaitDefinition(ctx, c, tc.id)
		if !ok || bait.category != 17 || bait.name != tc.name {
			t.Fatalf("%s 拟饵=%q 类别=%d", tc.id, bait.name, bait.category)
		}
		c.baits, c.onBoat, c.lureMask = []string{tc.id}, tc.onBoat, tc.mask
		got, _ := s.filterFishBaitSet(loc, c.baits, []string{"a_salmon"}, []float64{1}, c.now, c)
		t.Logf("%s 船上=%t 动作=%#x 候选=%v", tc.name, tc.onBoat, tc.mask, got)
		if (len(got) > 0) != tc.want {
			t.Errorf("%s 船上=%t 期望放行=%t，候选=%v", tc.name, tc.onBoat, tc.want, got)
		}
	}
}
