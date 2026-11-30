-- 移除与旧登录关联的临时播放回执，保留播放历史和歌单。
DELETE FROM idempotency WHERE route LIKE 'playback/%';
ALTER TABLE playback_sessions DROP COLUMN auth_session;
ALTER TABLE playback_sessions DROP COLUMN user_id;

-- 推荐页自身的 scope 已绑定来源和平台账号，原有页与顺序都保留。
DROP INDEX recommendation_page_history;
ALTER TABLE recommendation_pages DROP COLUMN owner_id;
CREATE INDEX recommendation_page_history ON recommendation_pages(scope, id DESC);
DROP TABLE auth_sessions;
DROP TABLE personal_profiles;
DROP TABLE users;
DROP FUNCTION music_new_user_playlists_fn();

-- 无独立设置的曲库沿用已有来源插件偏好，重复时优先曲库现值、再选最新修订。
INSERT INTO plugin_settings(owner,plugin_id,revision,document)
SELECT 'admin',plugin_id,revision,document FROM (
    SELECT plugin_id,revision,document,
           row_number() OVER (PARTITION BY plugin_id ORDER BY revision DESC,owner) AS priority
    FROM plugin_settings WHERE owner NOT IN ('admin','__musicfs_system__')
) preferences WHERE priority=1
ON CONFLICT(owner,plugin_id) DO NOTHING;
DELETE FROM plugin_settings WHERE owner NOT IN ('admin','__musicfs_system__');
-- 音效由播放器保存与执行；删除旧部署音效参数。
DELETE FROM plugin_settings WHERE plugin_id IN ('musicfs.dsp.pipeline','musicfs.dsp.global');

-- 旧缓存可能带有服务端音效，保留原始音源，播放时按新传输配置重建。
DELETE FROM processed_cache;
DROP INDEX processed_cache_owner;
ALTER TABLE processed_cache DROP COLUMN owner;
CREATE INDEX processed_cache_recent ON processed_cache(last_used_at);
