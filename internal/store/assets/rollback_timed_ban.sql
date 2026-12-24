-- 仅供停服、备份玩家库后手工回退到不识别 ban_login_notice 的版本。
-- 用 sqlite3 -bail 执行，任意错误都应中止并关闭连接，禁止在运行中执行。
BEGIN IMMEDIATE;

-- 旧版只识别 banned。保留仍生效的期限和理由，回退期间由管理员按时解封。
UPDATE profile SET banned=0, ban_until=0, ban_reason=''
WHERE banned<>0 AND ban_until>0 AND ban_until<=unixepoch();

-- 旧 seed 要求表归属与旧版本一致。摘要仅用于拒绝提示，清理不会恢复登录凭据。
DROP TABLE IF EXISTS ban_login_notice;
-- 按文件名清理本功能新旧登记，不误删占用相同版本号的其他迁移。
DELETE FROM schema_migrations WHERE name IN (
    'migrations/00119_ban_login_notice.sql',
    'migrations/00121_ban_login_notice.sql',
    'migrations/00123_ban_login_notice.sql'
);
COMMIT;
