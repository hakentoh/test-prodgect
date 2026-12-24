-- 后台咖啡厅悬赏：按水域覆盖 10 个槽位，并记录「立即刷单」的序号与时间锚点。
--
-- version 跨重置单调递增：重置只把 active 置 0 并清空槽位，不删除版本行，
-- 否则「恢复内置 → 再保存」会从 1 重来，按同一订单键命中上一轮的旧行。
-- refresh_seq 同样单调递增：内置报价没有覆盖版本可换，靠序号区分每一轮刷单，
-- 并混入生成侧随机种子，避免同周期内重复刷单只换 order_id、不换题目。
CREATE TABLE IF NOT EXISTS cafe_bounty_water(
    level_key TEXT PRIMARY KEY,
    version INTEGER NOT NULL DEFAULT 0,
    active INTEGER NOT NULL DEFAULT 1,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_ts REAL NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS cafe_bounty_slot(
    level_key TEXT NOT NULL,
    slot INTEGER NOT NULL,
    species TEXT NOT NULL,
    min_weight_g INTEGER NOT NULL,
    quantity INTEGER NOT NULL,
    reward_cents INTEGER NOT NULL,
    period_seconds INTEGER NOT NULL,
    PRIMARY KEY (level_key, slot)
);

CREATE TABLE IF NOT EXISTS cafe_bounty_refresh(
    level_key TEXT PRIMARY KEY,
    refresh_seq INTEGER NOT NULL DEFAULT 0,
    refreshed_at INTEGER NOT NULL DEFAULT 0,
    refreshed_by TEXT NOT NULL DEFAULT '',
    refreshed_ts REAL NOT NULL DEFAULT 0
);
