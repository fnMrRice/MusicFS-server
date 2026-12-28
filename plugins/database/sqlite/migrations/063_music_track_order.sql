-- 标题页使用 NOCASE，曲目编号按原始字节顺序打破同名并列。
DROP INDEX music_tracks_title;
CREATE INDEX music_tracks_title ON music_tracks(owner, title COLLATE NOCASE, id);
