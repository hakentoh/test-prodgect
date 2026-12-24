package gameserver

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"
)

func TestFishQueryReplyCompactReference(t *testing.T) {
	result := &FishQueryResponse{AsOf: "2026-11-08T05:38:00Z", Plans: []FishQueryPlan{
		{MapName: "旧奥斯特罗格湖", BaitName: "亮片", RigType: 5, RigName: "路亚", Chance: .1, TheoreticalPerHour: 80,
			References: []FishQueryReference{{Coordinate: "45:12", Catches: 100}}},
		{MapName: "旧奥斯特罗格湖", BaitName: "蚯蚓", RigType: 1, RigName: "浮钓", Chance: .183, TheoreticalPerHour: 65.88,
			EquivalentBaits: 3, References: []FishQueryReference{{Coordinate: "45:12", Catches: 100}}},
		{MapName: "旧奥斯特罗格湖", BaitName: "蛆", RigType: 12, RigName: "底钓", Chance: .125, TheoreticalPerHour: 45,
			References: []FishQueryReference{{Coordinate: "45:12", Catches: 100}}},
	}}
	want := "旧奥斯特罗格湖 · 河鲈\n" +
		"【路亚】\n1. 亮片 · 路亚 · 理论 80.00条/小时\n" +
		"【手杆】\n1. 蚯蚓（同效饵 3 个） · 浮钓 · 理论 65.88条/小时\n" +
		"【底钓】\n1. 蛆 · 底钓 · 理论 45.00条/小时\n" +
		"攻略参考点：45:12（未参与概率计算）\n" +
		"理论速率不计搏鱼、收鱼时间。"
	if got := formatFishQueryReply("河鲈", result); got != want {
		t.Fatalf("reply = %q; want %q", got, want)
	}
}

func TestFishQueryReplyKeepsCalculatedLocationsSeparate(t *testing.T) {
	x, z := 425.0, 495.0
	result := &FishQueryResponse{Plans: []FishQueryPlan{
		{MapName: "测试湖", BaitName: "饵一", RigType: 5, RigName: "路亚", Action: "jig", Chance: .1, X: &x, Z: &z,
			CoordinateKind: "manual", References: []FishQueryReference{{Coordinate: "99:99"}}},
	}}
	reply := formatFishQueryReply("河鲈", result)
	if !strings.Contains(reply, "路亚·阶梯") || !strings.Contains(reply, "世界落点 X 425.0 / Z 495.0") ||
		strings.Contains(reply, "声呐") || strings.Contains(reply, "米钓点") || strings.Contains(reply, "99:99") {
		t.Fatalf("manual position mixed with a chart zone or reference: %s", reply)
	}
	result.Plans[0].MapName, result.Plans[0].Zone, result.Plans[0].CoordinateKind = "挪威海", 7, "sea_grid"
	if reply := formatFishQueryReply("鳕鱼", result); !strings.Contains(reply, "声呐区7") || strings.Contains(reply, "米钓点") {
		t.Fatalf("missing chart zone: %s", reply)
	}
	x, z = 3282, -925
	result.Plans[0].Map, result.Plans[0].Zone = "level_012_north_sea", 252
	if reply := formatFishQueryReply("剑鱼", result); !strings.Contains(reply, "80米钓点") {
		t.Errorf("未展示玩家在海图上看到的钓点：%s", reply)
	}
}

func TestFishQueryReplyLimitedAndNoInventedCoordinate(t *testing.T) {
	result := &FishQueryResponse{}
	if got := formatFishQueryReply("河鲈", result); got != "河鲈\n当前地图、当前条件没有可行方案，可指定其他地图。" {
		t.Fatalf("empty reply = %s", got)
	}
	for range 4 {
		result.Plans = append(result.Plans, FishQueryPlan{MapName: "测试湖", BaitName: "饵", RigType: 1, RigName: "浮钓", Chance: .001, TheoreticalPerHour: .36, Action: "drift"})
	}
	got := formatFishQueryReply("河鲈", result)
	if strings.Contains(got, "4.") || !strings.Contains(got, "3. 饵 · 浮钓·顺水漂流 · 理论 0.36条/小时") ||
		!strings.Contains(got, "仅列出当前条件下有可行方案的钓法。") ||
		strings.Contains(got, "参考点") || strings.Contains(got, "落点") || strings.Contains(got, "饵深") {
		t.Fatalf("too many plans, unnecessary fields or invented position: %s", got)
	}
}

func TestFishQueryPlayerOffsetUsesMapCoordinateScale(t *testing.T) {
	region := FishQueryRegion{MinX: 80, MinZ: 96, MaxX: 88, MaxZ: 104}
	// 3/9 是场景相对世界坐标，不除以 5：地图 70:100 对应上报 350:500。
	got, ok := formatFishQueryPlayerOffset(region, fishQueryPlayerRef{x: 350, z: 500, ok: true})
	if !ok || got != "距你约 50 米（地图差 X +10.0 / Z 0，直线）" {
		t.Fatalf("offset = %q, %v", got, ok)
	}
	// 玩家已在格内：最近点就是自己，距离为 0，不给方向。
	if got, ok := formatFishQueryPlayerOffset(region, fishQueryPlayerRef{x: 420, z: 500, ok: true}); !ok || got != "距你约 0 米（地图差 X 0 / Z 0，直线）" {
		t.Fatalf("inside offset = %q, %v", got, ok)
	}
	// 两个轴都有差：按 hypot 换算，1 显示单位 = 5 世界单位。
	// 地图 70:90 到区域最近点 80:96，差 +10 / +6，5×hypot(10,6)≈58。
	if got, ok := formatFishQueryPlayerOffset(region, fishQueryPlayerRef{x: 350, z: 450, ok: true}); !ok || got != "距你约 58 米（地图差 X +10.0 / Z +6.0，直线）" {
		t.Fatalf("diagonal offset = %q, %v", got, ok)
	}
	if _, ok := formatFishQueryPlayerOffset(region, fishQueryPlayerRef{}); ok {
		t.Fatal("没有位置上报时仍给出距离")
	}
	if _, ok := formatFishQueryPlayerOffset(FishQueryRegion{MinX: 88, MinZ: 96, MaxX: 80, MaxZ: 104}, fishQueryPlayerRef{x: 350, z: 500, ok: true}); ok {
		t.Fatal("区域范围颠倒时仍给出距离")
	}
}

func TestFishQueryReplyOffsetOnlyForSameMapWithPosition(t *testing.T) {
	result := &FishQueryResponse{WaterFiltered: true, Plans: []FishQueryPlan{{
		Map: "level_016_yama", MapName: "亚马河", BaitName: "亮片", RigType: 5, RigName: "路亚",
		CoordinateKind: "inland_region", Region: &FishQueryRegion{MinX: 80, MinZ: 96, MaxX: 88, MaxZ: 104},
	}}}
	ref := fishQueryPlayerRef{x: 350, z: 500, ok: true}
	if got := formatFishQueryReplyWithPlayer("大鳞麻哈鱼", result, ref, "level_016_yama"); !strings.Contains(got, "距你约 50 米") {
		t.Fatalf("同图有位置时缺距离：%s", got)
	}
	// 跨图：3/9 是玩家当前场景的相对坐标，与另一张图的区域不可比。
	if got := formatFishQueryReplyWithPlayer("大鳞麻哈鱼", result, ref, "level_015_tunguska"); strings.Contains(got, "距你") {
		t.Fatalf("跨图仍给出距离：%s", got)
	}
	// 本次会话没有 3/9 上报：不编距离。
	if got := formatFishQueryReplyWithPlayer("大鳞麻哈鱼", result, fishQueryPlayerRef{}, "level_016_yama"); strings.Contains(got, "距你") {
		t.Fatalf("无位置仍给出距离：%s", got)
	}
	// 距离行只陈述几何事实，可达性口径留在帮助里。
	for _, detail := range []string{"不保证", "可达", "五点", "粗筛"} {
		if got := formatFishQueryReplyWithPlayer("大鳞麻哈鱼", result, ref, "level_016_yama"); strings.Contains(got, detail) {
			t.Fatalf("回复出现帮助专属口径 %q：%s", detail, got)
		}
	}
}

func TestFishQueryHelpStatesReachabilityLimit(t *testing.T) {
	for _, detail := range []string{"有本图水域数据时", "格内有水域依据", "水域数据不足时不推荐区域", "不保证人能走到岸边", "不是路线"} {
		if !strings.Contains(fishQueryHelp, detail) {
			t.Fatalf("帮助缺少可达性说明 %q：%s", detail, fishQueryHelp)
		}
	}
}

func TestFishQueryPlayerPositionRequiresCurrentSessionAndMap(t *testing.T) {
	s, _ := newRigTestServer(t)
	sess := newProbeSess(s)
	sess.ID = 77
	s.setLevel(sess.Userid, "level_016_yama")
	st := s.stateFor(sess.Userid)

	body := make([]byte, 17)
	copy(body, []byte{0x01, 0x35, 0x01, 0x00, 0x00})
	binary.LittleEndian.PutUint32(body[5:], math.Float32bits(350))
	binary.LittleEndian.PutUint32(body[9:], math.Float32bits(0))
	binary.LittleEndian.PutUint32(body[13:], math.Float32bits(500))
	hPositionReport(&Ctx{Sess: sess, Body: body})

	st.mu.Lock()
	gotSessionID, gotLevel := st.PosSessionID, st.PosLevel
	st.mu.Unlock()
	if gotSessionID != sess.ID || gotLevel != "level_016_yama" {
		t.Fatalf("位置来源 = session %d / level %q，期望 %d / level_016_yama", gotSessionID, gotLevel, sess.ID)
	}
	if got := s.fishQueryPlayerPosition(sess.Userid, sess.ID, "level_016_yama"); !got.ok || got.x != 350 || got.z != 500 {
		t.Fatalf("本次会话同图位置不可用: %+v", got)
	}
	if got := s.fishQueryPlayerPosition(sess.Userid, sess.ID+1, "level_016_yama"); got.ok {
		t.Fatalf("旧会话位置仍可用: %+v", got)
	}
	if got := s.fishQueryPlayerPosition(sess.Userid, sess.ID, "level_015_tunguska"); got.ok {
		t.Fatalf("跨图位置仍可用: %+v", got)
	}
}

func TestFishQueryHelpWaitNotice(t *testing.T) {
	if !strings.Contains(fishQueryHelp, "约3秒") || !strings.Contains(fishQueryHelp, "个人消息返回") {
		t.Fatalf("help does not explain query wait: %s", fishQueryHelp)
	}
}

func TestFishQueryPortugueseReplyHasNoChinese(t *testing.T) {
	result := &FishQueryResponse{Plans: []FishQueryPlan{
		{MapName: "Rio Tunguska", Bait: "worm_01", BaitName: "蚯蚓", RigType: 1, RigName: "浮钓", TheoreticalPerHour: 12.5, EquivalentBaits: 2},
	}}
	result.Plans[0].BaitName = "Minhoca"
	got := formatFishQueryReplyLang("pt", "Pardelha Comum", result)
	if strings.ContainsAny(got, "当前地图理论条小时路亚手杆底钓【】") {
		t.Fatalf("portuguese reply still has Chinese chrome: %s", got)
	}
	if !strings.Contains(got, "Pardelha Comum") || !strings.Contains(got, "Minhoca") || !strings.Contains(got, "peixes/hora") {
		t.Fatalf("portuguese reply missing expected text: %s", got)
	}
	if fishQueryCopyFor("pt").isHelp("ajuda") == false || fishQueryCopyFor("zh").isHelp("帮助") == false {
		t.Fatal("help aliases missing")
	}
}

func TestFishQueryReplyExplanationsMovedToHelp(t *testing.T) {
	result := &FishQueryResponse{WaterFiltered: true, Plans: []FishQueryPlan{{MapName: "铜湖", BaitName: "饵", RigType: 5, CoordinateKind: "inland_region", Region: &FishQueryRegion{MinX: 40, MinZ: 48, MaxX: 48, MaxZ: 56}}}}
	got := formatFishQueryReply("绯写锦鲤", result)
	for _, detail := range []string{"粗筛", "不保证", "五点", "混合格", "预测", "单竿"} {
		if strings.Contains(got, detail) || !strings.Contains(fishQueryHelp, detail) {
			t.Fatalf("detail %q should be help-only: reply=%s help=%s", detail, got, fishQueryHelp)
		}
	}
	if !strings.HasSuffix(got, "理论速率不计搏鱼、收鱼时间。") {
		t.Fatalf("missing short rate explanation: %s", got)
	}
}

func TestFishQuerySpeciesOnlyHelp(t *testing.T) {
	if !strings.HasPrefix(fishQueryHelp, "发送：鱼名 [地图]\n") {
		t.Fatalf("help does not describe species-only syntax: %s", fishQueryHelp)
	}
	for _, removed := range []string{"普通", "达标", "星", "奖杯", "蓝", "档位"} {
		if strings.Contains(fishQueryHelp, removed) {
			t.Fatalf("help still advertises grade %q: %s", removed, fishQueryHelp)
		}
	}
}

func TestFishQuerySpeciesOnlyCommands(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	const uid int64 = 1000001
	const mapKey = "level_015_tunguska"
	if _, err := db.SQL.Exec(`UPDATE loc_alias SET alias=? WHERE alias='level_900_rules'`, mapKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	s.setLevel(uid, mapKey)
	sess := &Session{Srv: s, Userid: uid}
	for _, text := range []string{"常见拟鲤", "常见拟鲤 rules-test", "查鱼 常见拟鲤", "查询 常见拟鲤 " + mapKey} {
		t.Run(text, func(t *testing.T) {
			got := s.fishQueryReply(t.Context(), sess, text)
			if !strings.HasPrefix(got, "rules-test · 常见拟鲤\n【") || !strings.Contains(got, "\n1. ") || strings.Contains(got, "及以上") {
				t.Fatalf("species-only query returned %q", got)
			}
		})
	}
	for _, grade := range []string{"普通", "达标", "星", "奖杯", "蓝", "蓝冠"} {
		t.Run("removed/"+grade, func(t *testing.T) {
			if got := s.fishQueryReply(t.Context(), sess, "常见拟鲤 "+grade); got != "地图未识别，请用地图全名或level编号" {
				t.Fatalf("grade suffix is still interpreted as a filter: %q", got)
			}
			if got := s.fishQueryReply(t.Context(), sess, "常见拟鲤 "+mapKey+" "+grade); got != fishQueryHelp {
				t.Fatalf("extra grade argument is still accepted: %q", got)
			}
		})
	}
}

func TestFishQueryPortugueseMultiWordNames(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	const uid int64 = 1000001
	const mapKey = "level_015_tunguska"
	if _, err := db.SQL.Exec(`UPDATE loc_alias SET alias=? WHERE alias='level_900_rules'`, mapKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	s.setLevel(uid, mapKey)
	setChatTestLanguage(t, s, "pt")
	sess := &Session{Srv: s, Userid: uid}
	for _, input := range []string{
		"Pardelha Comum",
		"Pardelha Comum rules-test",
		"consultar Pardelha Comum rules-test",
		"Consultar Pardelha Comum " + mapKey,
	} {
		t.Run(input, func(t *testing.T) {
			got := s.fishQueryReply(t.Context(), sess, input)
			if !strings.HasPrefix(got, "rules-test · Pardelha Comum\n[") || !strings.Contains(got, "peixes/hora") {
				t.Fatalf("Portuguese multi-word query returned %q", got)
			}
		})
	}
	if got, want := s.fishQueryReply(t.Context(), sess, "Peixe branco amplo"), "Peixe branco amplo\n"+fishQueryPT.noPlan; got != want {
		t.Fatalf("Peixe-prefixed fish name = %q; want %q", got, want)
	}
	if !strings.Contains(fishQueryPT.help, "Pardelha Comum level_015_tunguska") {
		t.Fatalf("Portuguese help example is not a queryable name/map pair: %s", fishQueryPT.help)
	}
}

func TestFishQueryReplyExpiredDeadline(t *testing.T) {
	s, _ := seedBaitWeightTest(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	// A timeout during name resolution must not be reported as unavailable data.
	got := s.fishQueryReply(ctx, &Session{Srv: s, Userid: 1000001}, "常见拟鲤")
	if want := "查询超时（计算预算3秒），请稍后重试。"; got != want {
		t.Fatalf("timeout reply=%q, want %q", got, want)
	}
}
