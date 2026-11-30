-- 按平台曲目标签索引候选，跨重启保存尚待核实的作曲署名。
ALTER TABLE playlist_link_additions ADD COLUMN composer_match TEXT CHECK(composer_match IS NULL OR musicfs_json_valid(composer_match));
-- 索引重建使用受限的 search_path；在迁移时绑定被调用的路径函数。
CREATE OR REPLACE FUNCTION musicfs_json_text(doc text, path text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN (SELECT CASE v WHEN 'true'::jsonb THEN '1' WHEN 'false'::jsonb THEN '0' ELSE v #>> '{}' END
        FROM (SELECT doc::jsonb #> musicfs_json_path(path) AS v) input);
CREATE INDEX tracks_online_playlist_title ON tracks(owner,lower(trim(musicfs_json_text(document,'$.title')) COLLATE "C"))
 WHERE root_id='online-audio' AND path='';
