-- 生态编辑器基础权重上限从测试期 199 收回服务器静态原值 100（整数）。
-- 已有高于 100 的配置直接截断到 100；不改 fish_weight_override 等判鱼覆盖表。
UPDATE fish_paint SET weight=100 WHERE weight>100;
UPDATE brush_weight_preset SET weight=100 WHERE weight>100;
