-- 歌名、专辑已匹配而平台作曲待核实的任务与确定的追加共用持久队列。
ALTER TABLE playlist_link_additions ADD COLUMN composer_match TEXT CHECK(composer_match IS NULL OR json_valid(composer_match));
CREATE INDEX tracks_online_playlist_title ON tracks(owner,lower(trim(json_extract(document,'$.title'))))
 WHERE root_id='online-audio' AND path='';
