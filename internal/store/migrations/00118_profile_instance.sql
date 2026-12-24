-- 同一 UID 在同一秒内也可能删档重建。标识只在建档时生成，更新进度或重登不会更换。
INSERT OR IGNORE INTO kv(k, v)
SELECT 'profile-instance:' || uid, lower(hex(randomblob(16))) FROM profile;

-- 升级时冻结旧版已排队指令的目标，防止消费前同 UID 的角色被重建。
UPDATE admin_queue SET payload=json_set(payload, '$.profile_instance', COALESCE(
    (SELECT v FROM kv WHERE k='profile-instance:' || json_extract(payload,'$.uid')), ''))
WHERE json_valid(payload) AND json_extract(payload,'$.op')='delete_profile'
  AND json_extract(payload,'$.profile_instance') IS NULL;

CREATE TRIGGER IF NOT EXISTS profile_instance_insert AFTER INSERT ON profile
BEGIN
    INSERT INTO kv(k, v) VALUES ('profile-instance:' || NEW.uid, lower(hex(randomblob(16))))
    ON CONFLICT(k) DO UPDATE SET v=excluded.v;
END;

CREATE TRIGGER IF NOT EXISTS profile_instance_delete AFTER DELETE ON profile
BEGIN
    DELETE FROM kv WHERE k='profile-instance:' || OLD.uid;
END;
