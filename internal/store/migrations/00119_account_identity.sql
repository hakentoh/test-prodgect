-- 单独删档会清理 :uid 形式的玩家键。账号实例跟随账号生命周期，使用 / 分隔。
INSERT OR IGNORE INTO kv(k, v)
SELECT 'account-instance/' || userid, lower(hex(randomblob(16))) FROM gw_account;

CREATE TRIGGER IF NOT EXISTS account_instance_insert AFTER INSERT ON gw_account
BEGIN
    INSERT INTO kv(k, v) VALUES ('account-instance/' || NEW.userid, lower(hex(randomblob(16))))
    ON CONFLICT(k) DO UPDATE SET v=excluded.v;
END;

CREATE TRIGGER IF NOT EXISTS account_instance_delete AFTER DELETE ON gw_account
BEGIN
    DELETE FROM kv WHERE k='account-instance/' || OLD.userid;
END;

-- 网关和后台共同保留设备 UID。删档和删账号都不解除历史 IP 映射。
CREATE TABLE IF NOT EXISTS gw_ip_uid(
    host TEXT PRIMARY KEY NOT NULL,
    userid INTEGER NOT NULL UNIQUE CHECK(userid > 0)
);
