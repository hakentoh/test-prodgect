package paint

import (
	"context"
	"io/fs"
	"strings"
	"testing"
)

// 生态编辑器基础权重上限已收回服务器静态原值 100（int），不再是测试期的 199。
func TestPaintWeightCapMatchesServerStatic100(t *testing.T) {
	if PaintWeightCap != 100 {
		t.Fatalf("PaintWeightCap=%d，期望服务器静态原值 100", PaintWeightCap)
	}
	d := &testDeps{}
	out, err := NewService(d).ListPaint(context.Background(), "琥珀湖")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := out["weight_limit"].(int); !ok || got != 100 {
		t.Fatalf("weight_limit=%v，期望 int 100", out["weight_limit"])
	}
}

// 单条保存与整图导入都要把历史 199 上限的旧值截到 100，且不再报错阻断。
func TestPaintWeightClampedToCap(t *testing.T) {
	ctx := context.Background()

	d := &testDeps{}
	p := &FishPaint{Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 150, Color: "#fff"}
	if _, _, err := NewService(d).SavePaint(ctx, p, "test"); err != nil {
		t.Fatalf("超过旧上限的权重应截断保存，不应报错: %v", err)
	}
	if len(d.savedWeights) != 1 || d.savedWeights[0] != 100 {
		t.Fatalf("保存权重未截到 100: %+v", d.savedWeights)
	}

	d2 := &testDeps{}
	b := &FishBundle{
		Format: FishBundleFormat, Version: BundleVersion, Loc: "来源图",
		Rows: []FishPaint{{FishKey: "carp", Mode: "global", Weight: 199, Color: "#fff"}},
	}
	if _, err := NewService(d2).ImportFishBundle(ctx, b, "琥珀湖", "test"); err != nil {
		t.Fatalf("老导出包超上限应截断导入，不应报错: %v", err)
	}
	if len(d2.replacedRows) != 1 || d2.replacedRows[0].Weight != 100 {
		t.Fatalf("导入权重未截到 100: %+v", d2.replacedRows)
	}
}

// 前端输入框上限必须与后端常量同源为 100（int 字面量），测试期 199 不允许回潮。
func TestPaintWebWeightCapMatchesServer(t *testing.T) {
	b, err := fs.ReadFile(WebFS(), "paint.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "const W_MAX = 100;") {
		t.Fatal("paint.js 前端上限未设为 100")
	}
	if strings.Contains(s, "W_MAX = 199") || strings.Contains(s, "13–199") {
		t.Fatal("paint.js 仍残留测试期 199 上限")
	}
	if !strings.Contains(s, "max: String(W_MAX)") {
		t.Fatal("基础权重输入框未绑定 W_MAX 上限")
	}
}
